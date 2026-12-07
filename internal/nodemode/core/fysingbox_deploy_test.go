package core

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestBundledFysingboxAssetsDecompressAndMatchSHA256(t *testing.T) {
	for _, rawArch := range []string{"x86_64", "aarch64"} {
		spec, err := normalizeFysingboxArch(rawArch)
		if err != nil {
			t.Fatalf("normalizeFysingboxArch(%q) failed: %v", rawArch, err)
		}
		asset, err := loadVerifiedLocalFysingboxAsset(spec)
		if err != nil {
			t.Fatalf("loadVerifiedLocalFysingboxAsset(%s) failed: %v", spec.Arch, err)
		}
		if len(asset.gzBytes) < 1024*1024 || len(asset.rawBytes) < 10*1024*1024 {
			t.Fatalf("unexpected asset sizes for %s: gz=%d raw=%d", spec.Arch, len(asset.gzBytes), len(asset.rawBytes))
		}
		// Verify ELF magic header (\x7fELF)
		if !bytes.HasPrefix(asset.rawBytes, []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("expected Linux ELF binary for %s", spec.Arch)
		}
		sum := sha256.Sum256(asset.rawBytes)
		if got := hex.EncodeToString(sum[:]); got != spec.SHA256 {
			t.Fatalf("SHA256 mismatch for %s: got %s, want %s", spec.Arch, got, spec.SHA256)
		}
	}

	if _, err := normalizeFysingboxArch("mips64"); err == nil {
		t.Fatal("expected unsupported arch mips64 to return error")
	}
}

func TestBuildFysingboxDeployScriptIncludesAtomicUpgradeAndRollback(t *testing.T) {
	spec, err := normalizeFysingboxArch("amd64")
	if err != nil {
		t.Fatal(err)
	}
	script := buildFysingboxDeployScript("/tmp/santianshell-fysingbox.abc123", spec)
	required := []string{
		`staged_src='/tmp/santianshell-fysingbox.abc123'`,
		`expected_sha='` + FysingboxLinuxAMD64SHA + `'`,
		`staging_bin="/etc/sing-box/bin/sing-box.fysingbox.staging"`,
		`"$staging_bin" check -c /etc/sing-box/config.json -C /etc/sing-box/conf`,
		`vendor_bak="/etc/sing-box/bin/sing-box.vendor.bak"`,
		`prev_bak="/etc/sing-box/bin/sing-box.prev.bak"`,
		`mv -f "$staging_bin" "$target_bin"`,
		`ln -sf "$target_bin" /usr/local/bin/sing-box`,
		`systemctl restart sing-box`,
		`cp -pf "$prev_bak" "$target_bin"`,
		`DNS=1.1.1.1 8.8.8.8`,
		`iptables -C INPUT -p tcp --dport 10000:65000 -j ACCEPT`,
	}
	for _, want := range required {
		if !strings.Contains(script, want) {
			t.Fatalf("fysingbox deploy script missing %q", want)
		}
	}
}

func TestDeploySingboxStreamsAndInstallsFysingboxEndToEnd(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	serverCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var uploadedSHA atomic.Value
	var deployExecuted atomic.Bool

	go func() {
		for {
			rawConn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func(nc net.Conn) {
				defer nc.Close()
				sConn, chans, reqs, hsErr := ssh.NewServerConn(nc, serverCfg)
				if hsErr != nil {
					return
				}
				defer sConn.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "session" {
						_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, chReqs, chErr := newCh.Accept()
					if chErr != nil {
						continue
					}
					go func(channel ssh.Channel, in <-chan *ssh.Request) {
						defer channel.Close()
						for req := range in {
							if req.Type != "exec" || len(req.Payload) < 4 {
								if req.WantReply {
									_ = req.Reply(false, nil)
								}
								continue
							}
							cmdText := string(req.Payload[4:])
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							switch {
							case strings.Contains(cmdText, "TMP_PATH="):
								_, _ = io.WriteString(channel, "ARCH=x86_64\nHAS_GZIP=1\nHAS_SHA256=1\nHAS_DL=1\nCURRENT_SHA=000000\nTMP_PATH=/tmp/santianshell-fysingbox.mock1\n")
							case strings.Contains(cmdText, "try_pull"):
								// 模拟直拉不可达，自动回退本地内置包流式上传
								_, _ = io.WriteString(channel, "PREFETCH_OK=0\n")
							case strings.Contains(cmdText, "gzip -dc >"):
								gzData, _ := io.ReadAll(channel)
								zr, zErr := gzip.NewReader(bytes.NewReader(gzData))
								if zErr != nil {
									_, _ = io.WriteString(channel.Stderr(), zErr.Error())
									_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 1})
									return
								}
								raw, _ := io.ReadAll(zr)
								_ = zr.Close()
								sum := sha256.Sum256(raw)
								uploadedSHA.Store(hex.EncodeToString(sum[:]))
							case strings.Contains(cmdText, "sing-box.fysingbox.staging"):
								deployExecuted.Store(true)
								_, _ = io.WriteString(channel, "sing-box version "+FysingboxCoreVersion+"\n")
							}
							_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
							return
						}
					}(ch, chReqs)
				}
			}(rawConn)
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	connector := func(v VPS, _ int) (*ssh.Client, func(), error) {
		c, dialErr := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
			User:            v.Username,
			Auth:            []ssh.AuthMethod{ssh.Password(v.Password)},
			HostKeyCallback: ssh.FixedHostKey(hostSigner.PublicKey()),
		})
		if dialErr != nil {
			return nil, nil, dialErr
		}
		return c, func() { _ = c.Close() }, nil
	}

	svc := NewServiceWithConnectors(t.TempDir(), connector, connector)
	if err := svc.SaveVPS(VPS{
		Alias:    "test-fy",
		Address:  host,
		Port:     port,
		Username: "root",
		Password: "secret",
	}); err != nil {
		t.Fatal(err)
	}

	res := svc.DeploySingbox("test-fy")
	if !res.Success {
		t.Fatalf("DeploySingbox failed: %+v", res)
	}
	gotSHA, _ := uploadedSHA.Load().(string)
	if gotSHA != FysingboxLinuxAMD64SHA {
		t.Fatalf("uploaded fysingbox SHA256 = %q, want %q", gotSHA, FysingboxLinuxAMD64SHA)
	}
	if !deployExecuted.Load() {
		t.Fatal("expected atomic fysingbox deploy script to be executed")
	}
	if !strings.Contains(res.Message, FysingboxCoreVersion) {
		t.Fatalf("expected result message to mention %s, got %q", FysingboxCoreVersion, res.Message)
	}
}
