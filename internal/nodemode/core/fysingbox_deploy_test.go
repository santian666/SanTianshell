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
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestGitRepoFysingboxKernelAssetsDecompressAndMatchSHA256(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to locate test source path")
	}
	kernelDir := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "kernel", "fysingbox"))

	if FysingboxCoreVersion != "1.14.8-fysingbox-1.9.0" {
		t.Fatalf("unexpected FysingboxCoreVersion: %s", FysingboxCoreVersion)
	}
	sumsBytes, err := os.ReadFile(filepath.Join(kernelDir, "SHA256SUMS.txt"))
	if err != nil {
		t.Fatalf("expected SHA256SUMS.txt in %s: %v", kernelDir, err)
	}
	sumsText := string(sumsBytes)

	for _, rawArch := range []string{"x86_64", "aarch64"} {
		spec, err := normalizeFysingboxArch(rawArch)
		if err != nil {
			t.Fatalf("normalizeFysingboxArch(%q) failed: %v", rawArch, err)
		}
		if !strings.Contains(sumsText, spec.SHA256+"  "+spec.BinName) {
			t.Fatalf("SHA256SUMS.txt does not contain %s  %s", spec.SHA256, spec.BinName)
		}
		urls := fysingboxGitDownloadURLs(spec)
		if len(urls) < 4 {
			t.Fatalf("expected redundant Git/CDN/mirror download URLs, got %v", urls)
		}

		gzPath := filepath.Join(kernelDir, spec.GzFileName)
		gzBytes, err := os.ReadFile(gzPath)
		if err != nil {
			t.Fatalf("expected kernel asset in Git repo at %s: %v", gzPath, err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
		if err != nil {
			t.Fatalf("gzip open %s failed: %v", gzPath, err)
		}
		rawBytes, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil {
			t.Fatalf("gzip read %s failed: %v", gzPath, err)
		}
		if !bytes.HasPrefix(rawBytes, []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("expected Linux ELF binary for %s", spec.Arch)
		}
		sum := sha256.Sum256(rawBytes)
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
	pullCmd := remoteFysingboxGitPullCommand("/tmp/santianshell-fysingbox.abc123", spec)
	for _, wantURL := range []string{
		"https://github.com/santian666/SanTianshell/releases/download/",
		"https://raw.githubusercontent.com/santian666/SanTianshell/main/kernel/fysingbox/fysingbox-linux-amd64.gz",
		"https://ghfast.top/",
	} {
		if !strings.Contains(pullCmd, wantURL) {
			t.Fatalf("remote Git pull command missing URL %q", wantURL)
		}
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

func TestDeploySingboxPullsDirectlyFromGitWithoutLocalUpload(t *testing.T) {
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

	var gitPullExecuted atomic.Bool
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
								_, _ = io.WriteString(channel, "ARCH=x86_64\nCURRENT_SHA=000000\nTMP_PATH=/tmp/santianshell-fysingbox.mock1\n")
							case strings.Contains(cmdText, "try_pull"):
								gitPullExecuted.Store(true)
								_, _ = io.WriteString(channel, "PULL_SOURCE=https://raw.githubusercontent.com/santian666/SanTianshell/main/kernel/fysingbox/fysingbox-linux-amd64.gz\nPREFETCH_OK=1\n")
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

	var progressCount atomic.Int32
	res := svc.DeploySingboxWithProgress("test-fy", func(ev DeployProgressEvent) {
		progressCount.Add(1)
	})
	if !res.Success {
		t.Fatalf("DeploySingboxWithProgress failed: %+v", res)
	}
	if !gitPullExecuted.Load() || !deployExecuted.Load() {
		t.Fatalf("expected remote Git pull (%v) and atomic deploy (%v)", gitPullExecuted.Load(), deployExecuted.Load())
	}
	if progressCount.Load() < 3 {
		t.Fatalf("expected progress events, got %d", progressCount.Load())
	}
}

func TestDeploySingboxFallsBackToLocalCacheSSHRelayWhenRemoteGitBlocked(t *testing.T) {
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

	var relayReceivedBytes atomic.Int64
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
								_, _ = io.WriteString(channel, "ARCH=x86_64\nCURRENT_SHA=000000\nTMP_PATH=/var/tmp/santianshell-fysingbox.mock2\n")
								_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
							case strings.Contains(cmdText, "try_pull"):
								_, _ = io.WriteString(channel.Stderr(), "远端无法从 GitHub / Git 镜像源拉取 fysingbox 内核包\n")
								_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 1})
							case strings.Contains(cmdText, "RELAY_OK=1"):
								gzStream, _ := io.ReadAll(channel)
								relayReceivedBytes.Store(int64(len(gzStream)))
								if verifyErr := verifyGzippedFysingboxSHA256(gzStream, FysingboxLinuxAMD64SHA); verifyErr != nil {
									_, _ = io.WriteString(channel.Stderr(), verifyErr.Error()+"\n")
									_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 1})
								} else {
									_, _ = io.WriteString(channel, "RELAY_OK=1\n")
									_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
								}
							case strings.Contains(cmdText, "sing-box.fysingbox.staging"):
								deployExecuted.Store(true)
								_, _ = io.WriteString(channel, "sing-box version "+FysingboxCoreVersion+"\n")
								_, _ = channel.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
							}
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
		Alias:    "dedione-2",
		Address:  host,
		Port:     port,
		Username: "root",
		Password: "secret",
	}); err != nil {
		t.Fatal(err)
	}

	res := svc.DeploySingboxWithProgress("dedione-2", nil)
	if !res.Success {
		t.Fatalf("expected SSH stream relay fallback to succeed when remote Git pull is blocked, got: %+v", res)
	}
	if relayReceivedBytes.Load() < 1024*1024 || !deployExecuted.Load() {
		t.Fatalf("expected gzipped kernel streamed over SSH (%d bytes) and deploy executed (%v)", relayReceivedBytes.Load(), deployExecuted.Load())
	}
}
