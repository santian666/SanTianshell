package core

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const (
	FysingboxCoreVersion     = "1.14.8-fysingbox-1.7.0"
	FysingboxLinuxAMD64SHA   = "99a36a84a34b9e2d663f88e5825e5466f0de01cc620326cb36da130b7b5a03fb"
	FysingboxLinuxARM64SHA   = "3fa5365fa01250ca703d46df4b026fc1c847a84c7962f04aa3a7780a797a747e"
	maxFysingboxBinaryBytes  = 128 * 1024 * 1024
)

type fysingboxArchSpec struct {
	Arch       string
	GzFileName string
	BinName    string
	SHA256     string
}

type cachedFysingboxAsset struct {
	gzBytes  []byte
	rawBytes []byte
}

var (
	fysingboxAssetCacheMu sync.Mutex
	fysingboxAssetCache   = make(map[string]cachedFysingboxAsset)
)

func normalizeFysingboxArch(unameArch string) (fysingboxArchSpec, error) {
	cleaned := strings.ToLower(strings.TrimSpace(unameArch))
	switch cleaned {
	case "x86_64", "amd64":
		return fysingboxArchSpec{
			Arch:       "amd64",
			GzFileName: "fysingbox-linux-amd64.gz",
			BinName:    "fysingbox-linux-amd64",
			SHA256:     FysingboxLinuxAMD64SHA,
		}, nil
	case "aarch64", "arm64":
		return fysingboxArchSpec{
			Arch:       "arm64",
			GzFileName: "fysingbox-linux-arm64.gz",
			BinName:    "fysingbox-linux-arm64",
			SHA256:     FysingboxLinuxARM64SHA,
		}, nil
	default:
		return fysingboxArchSpec{}, fmt.Errorf("不支持的远程服务器 CPU 架构 %q（fysingbox 仅支持 x86_64/amd64 与 aarch64/arm64）", strings.TrimSpace(unameArch))
	}
}

func resolveLocalFysingboxGzPath(executable string, gzFileName string) (string, error) {
	var candidates []string
	if strings.TrimSpace(executable) != "" {
		exeDir := filepath.Dir(executable)
		candidates = append(candidates,
			filepath.Join(exeDir, "tools", "fysingbox", gzFileName),
			filepath.Join(exeDir, "..", "..", "build", "windows", "tools", "fysingbox", gzFileName),
		)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		dir := wd
		for depth := 0; depth < 5; depth++ {
			candidates = append(candidates,
				filepath.Join(dir, "tools", "fysingbox", gzFileName),
				filepath.Join(dir, "build", "windows", "tools", "fysingbox", gzFileName),
			)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok && thisFile != "" {
		repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
		candidates = append(candidates, filepath.Join(repoRoot, "build", "windows", "tools", "fysingbox", gzFileName))
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		clean := filepath.Clean(c)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		if info, err := os.Stat(clean); err == nil && !info.IsDir() && info.Size() > 0 {
			return clean, nil
		}
	}
	return "", fmt.Errorf("未找到内置 fysingbox 内核包 (%s)，请确认发布包 tools/fysingbox 目录完整", gzFileName)
}

func loadVerifiedLocalFysingboxAsset(spec fysingboxArchSpec) (cachedFysingboxAsset, error) {
	fysingboxAssetCacheMu.Lock()
	if cached, ok := fysingboxAssetCache[spec.Arch]; ok && len(cached.gzBytes) > 0 && len(cached.rawBytes) > 0 {
		fysingboxAssetCacheMu.Unlock()
		return cached, nil
	}
	fysingboxAssetCacheMu.Unlock()

	exePath, _ := os.Executable()
	gzPath, err := resolveLocalFysingboxGzPath(exePath, spec.GzFileName)
	if err != nil {
		return cachedFysingboxAsset{}, err
	}
	gzBytes, err := os.ReadFile(gzPath)
	if err != nil {
		return cachedFysingboxAsset{}, fmt.Errorf("读取内置 fysingbox 内核包失败: %w", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return cachedFysingboxAsset{}, fmt.Errorf("解压内置 fysingbox 内核包失败: %w", err)
	}
	rawBytes, readErr := io.ReadAll(io.LimitReader(zr, maxFysingboxBinaryBytes+1))
	closeErr := zr.Close()
	if readErr != nil {
		return cachedFysingboxAsset{}, fmt.Errorf("读取解压后的 fysingbox 内核失败: %w", readErr)
	}
	if closeErr != nil {
		return cachedFysingboxAsset{}, fmt.Errorf("校验 fysingbox Gzip 流失败: %w", closeErr)
	}
	if len(rawBytes) == 0 || len(rawBytes) > maxFysingboxBinaryBytes {
		return cachedFysingboxAsset{}, errors.New("内置 fysingbox 内核大小异常")
	}
	sum := sha256.Sum256(rawBytes)
	actualSHA := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actualSHA, spec.SHA256) {
		return cachedFysingboxAsset{}, fmt.Errorf("内置 fysingbox (%s) SHA256 校验失败：期望 %s，实际 %s", spec.BinName, spec.SHA256, actualSHA)
	}

	asset := cachedFysingboxAsset{
		gzBytes:  gzBytes,
		rawBytes: rawBytes,
	}
	fysingboxAssetCacheMu.Lock()
	fysingboxAssetCache[spec.Arch] = asset
	fysingboxAssetCacheMu.Unlock()
	return asset, nil
}

type remoteFysingboxProbe struct {
	Arch       string
	HasGzip    bool
	CurrentSHA string
	TmpPath    string
}

func parseRemoteFysingboxProbe(stdout string) remoteFysingboxProbe {
	var p remoteFysingboxProbe
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "ARCH="):
			p.Arch = strings.TrimSpace(strings.TrimPrefix(line, "ARCH="))
		case strings.HasPrefix(line, "HAS_GZIP="):
			p.HasGzip = strings.TrimSpace(strings.TrimPrefix(line, "HAS_GZIP=")) == "1"
		case strings.HasPrefix(line, "CURRENT_SHA="):
			p.CurrentSHA = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "CURRENT_SHA=")))
		case strings.HasPrefix(line, "TMP_PATH="):
			p.TmpPath = strings.TrimSpace(strings.TrimPrefix(line, "TMP_PATH="))
		}
	}
	return p
}

func remoteFysingboxProbeCommand() string {
	return strings.Join([]string{
		`set -e`,
		`echo "ARCH=$(uname -m 2>/dev/null || echo unknown)"`,
		`if command -v gzip >/dev/null 2>&1; then echo "HAS_GZIP=1"; else echo "HAS_GZIP=0"; fi`,
		`cur_sha=""`,
		`if [ -f /etc/sing-box/bin/sing-box ] && command -v sha256sum >/dev/null 2>&1; then`,
		`  cur_sha=$(sha256sum /etc/sing-box/bin/sing-box 2>/dev/null | awk '{print $1}' || true)`,
		`fi`,
		`echo "CURRENT_SHA=$cur_sha"`,
		`tmp_bin=$(mktemp /tmp/santianshell-fysingbox.XXXXXX)`,
		`chmod 600 "$tmp_bin" 2>/dev/null || true`,
		`echo "TMP_PATH=$tmp_bin"`,
	}, "\n")
}

func buildFysingboxStreamWriteCommand(remoteTmpPath string, useGzip bool) string {
	quoted := shellQuote(remoteTmpPath)
	if useGzip {
		return "set -e; gzip -dc > " + quoted + " && chmod 0755 " + quoted
	}
	return "set -e; cat > " + quoted + " && chmod 0755 " + quoted
}

func buildFysingboxDeployScript(stagedTmpPath string, spec fysingboxArchSpec) string {
	return fmt.Sprintf(`
cd /
export TERM=xterm
set -e
staged_src=%s
expected_sha=%s
arch_bin_name=%s
install_url='https://github.com/233boy/sing-box/raw/main/install.sh'
install_mirror_url='https://ghfast.top/https://github.com/233boy/sing-box/raw/main/install.sh'
tmp_file=$(mktemp /tmp/vps-management-singbox.XXXXXX)
install_status=0
cleanup_deploy_tmp() {
  rm -f "$tmp_file" 2>/dev/null || true
  if [ -n "$staged_src" ]; then
    rm -f "$staged_src" 2>/dev/null || true
  fi
}
trap cleanup_deploy_tmp EXIT

ensure_base_packages_and_service() {
  if ! command -v jq >/dev/null 2>&1; then
    if command -v apt-get >/dev/null 2>&1; then
      DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq jq curl ca-certificates >/dev/null 2>&1 || true
    elif command -v dnf >/dev/null 2>&1; then
      dnf install -y -q jq curl ca-certificates >/dev/null 2>&1 || true
    elif command -v yum >/dev/null 2>&1; then
      yum install -y -q jq curl ca-certificates >/dev/null 2>&1 || true
    elif command -v apk >/dev/null 2>&1; then
      apk add --no-cache jq curl ca-certificates >/dev/null 2>&1 || true
    fi
  fi

  mkdir -p /etc/sing-box /etc/sing-box/bin /etc/sing-box/conf /var/log/sing-box
  chmod 755 /etc/sing-box /etc/sing-box/bin /etc/sing-box/conf 2>/dev/null || true

  if [ ! -f /etc/sing-box/config.json ]; then
    cat > /etc/sing-box/config.json <<'CFGEOF'
{
  "log": {
    "disabled": false,
    "level": "warn",
    "output": "/var/log/sing-box/sing-box.log",
    "timestamp": true
  },
  "dns": {
    "servers": [
      {
        "type": "local",
        "tag": "dns-local",
        "prefer_go": true
      }
    ]
  },
  "route": {
    "default_domain_resolver": "dns-local"
  }
}
CFGEOF
    chmod 644 /etc/sing-box/config.json 2>/dev/null || true
  fi

  if command -v systemctl >/dev/null 2>&1; then
    if [ ! -f /etc/systemd/system/sing-box.service ] && [ ! -f /lib/systemd/system/sing-box.service ] && [ ! -f /usr/lib/systemd/system/sing-box.service ]; then
      cat > /etc/systemd/system/sing-box.service <<'SVCEOF'
[Unit]
Description=sing-box service (fysingbox)
Documentation=https://sing-box.sagernet.org
After=network.target nss-lookup.target network-online.target

[Service]
CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_SYS_PTRACE CAP_DAC_READ_SEARCH
AmbientCapabilities=CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_SYS_PTRACE CAP_DAC_READ_SEARCH
Environment=ENABLE_DEPRECATED_MISSING_DOMAIN_RESOLVER=true
ExecStart=/etc/sing-box/bin/sing-box run -c /etc/sing-box/config.json -C /etc/sing-box/conf
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=5s
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
SVCEOF
    fi
  fi
}

%s

sb_path=$(command -v sb 2>/dev/null || true)
if [ -z "$sb_path" ]; then
  for p in /usr/local/bin/sb /usr/bin/sb /bin/sb /etc/sing-box/sb; do
    if [ -x "$p" ]; then
      sb_path="$p"
      break
    fi
  done
fi

# 仅在全新机器（尚未安装 sb 与 sing-box）时尝试初始化 233boy 管理脚本环境；后续统一强制替换为内置 fysingbox 内核
if [ -z "$sb_path" ] && [ ! -x /etc/sing-box/bin/sing-box ]; then
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout 15 --max-time 60 "$install_url" -o "$tmp_file" || curl -fsSL --connect-timeout 15 --max-time 60 "$install_mirror_url" -o "$tmp_file" || true
  elif command -v wget >/dev/null 2>&1; then
    wget -q --timeout=30 -O "$tmp_file" "$install_url" || wget -q --timeout=30 -O "$tmp_file" "$install_mirror_url" || true
  fi
  if [ -s "$tmp_file" ]; then
    bash "$tmp_file" || install_status=$?
  fi
  sb_path=$(command -v sb 2>/dev/null || true)
  if [ -z "$sb_path" ]; then
    for p in /usr/local/bin/sb /usr/bin/sb /bin/sb /etc/sing-box/sb; do
      if [ -x "$p" ]; then
        sb_path="$p"
        break
      fi
    done
  fi
fi

ensure_base_packages_and_service
protect_singbox_logs

target_bin="/etc/sing-box/bin/sing-box"
vendor_bak="/etc/sing-box/bin/sing-box.vendor.bak"
prev_bak="/etc/sing-box/bin/sing-box.prev.bak"
staging_bin="/etc/sing-box/bin/sing-box.fysingbox.staging"

if [ -n "$staged_src" ] && [ -f "$staged_src" ]; then
  if [ -n "$expected_sha" ] && command -v sha256sum >/dev/null 2>&1; then
    got_sha=$(sha256sum "$staged_src" | awk '{print $1}')
    if [ "$got_sha" != "$expected_sha" ]; then
      echo "[ERROR] 远端 fysingbox 内核 SHA256 校验不一致: 期望 $expected_sha，实际 $got_sha" >&2
      exit 1
    fi
  fi

  cp -f "$staged_src" "$staging_bin"
  chmod 0755 "$staging_bin"
  rm -f "$staged_src" 2>/dev/null || true

  echo "[STEP 1/4] 校验内置 fysingbox 内核版本与配置兼容性..."
  "$staging_bin" version | head -n 4
  if [ -f /etc/sing-box/config.json ]; then
    ENABLE_DEPRECATED_MISSING_DOMAIN_RESOLVER=true "$staging_bin" check -c /etc/sing-box/config.json -C /etc/sing-box/conf
  fi

  echo "[STEP 2/4] 备份原有内核二进制..."
  if [ -f "$target_bin" ] && [ ! -f "$vendor_bak" ]; then
    cp -p "$target_bin" "$vendor_bak" 2>/dev/null || true
  fi
  if [ -f "$target_bin" ]; then
    cp -pf "$target_bin" "$prev_bak" 2>/dev/null || true
  fi

  echo "[STEP 3/4] 原子替换 $target_bin 为 fysingbox 内核..."
  mv -f "$staging_bin" "$target_bin"
  chmod 0755 "$target_bin"
fi

if [ ! -x "$target_bin" ]; then
  echo "[ERROR] 未找到可执行的 fysingbox 内核文件: $target_bin" >&2
  exit 127
fi

mkdir -p /usr/local/bin /usr/bin 2>/dev/null || true
ln -sf "$target_bin" /usr/local/bin/sing-box 2>/dev/null || true
ln -sf "$target_bin" /usr/bin/sing-box 2>/dev/null || true

if [ -d /root/nsbsingbox/static/download ] && [ -n "$arch_bin_name" ]; then
  cp -pf "$target_bin" "/root/nsbsingbox/static/download/$arch_bin_name" 2>/dev/null || true
fi

if [ -n "$sb_path" ]; then
  "$sb_path" bbr >/dev/null 2>&1 || true
fi

if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload || true
  systemctl enable sing-box >/dev/null 2>&1 || true
  if ! systemctl restart sing-box; then
    echo "[ERROR] sing-box 服务启动失败，正在自动回滚原内核..." >&2
    if [ -f "$prev_bak" ]; then
      cp -pf "$prev_bak" "$target_bin"
      systemctl restart sing-box || true
    fi
    exit 1
  fi
  sleep 2
  if [ "$(systemctl is-active sing-box 2>/dev/null || true)" != "active" ]; then
    echo "[ERROR] sing-box 服务未进入 active 状态，正在自动回滚原内核..." >&2
    journalctl -u sing-box -n 25 --no-pager 2>&1 || tail -n 25 /var/log/sing-box/service.log 2>&1 || true
    if [ -f "$prev_bak" ]; then
      cp -pf "$prev_bak" "$target_bin"
      systemctl restart sing-box || true
    fi
    exit 1
  fi
elif [ -n "$sb_path" ]; then
  "$sb_path" restart || true
fi

echo "[STEP 4/4] fysingbox 内核部署与服务校验完成:"
"$target_bin" version | head -n 2
`,
		shellQuote(stagedTmpPath),
		shellQuote(strings.ToLower(spec.SHA256)),
		shellQuote(spec.BinName),
		protectSingboxLogsShellFunction(false),
	)
}

func (s *Service) deployFysingbox(alias string) CommandResult {
	vps, err := s.getVPS(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}

	client, release, err := s.acquireSSH(vps, 60)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "SSH 连接失败: " + err.Error()}
	}
	defer release()

	probeRes := executeSSH(client, remoteFysingboxProbeCommand(), 20)
	if !probeRes.Success {
		probeRes.Message = "探测远程服务器架构失败: " + firstNonEmpty(strings.TrimSpace(probeRes.Stderr), strings.TrimSpace(probeRes.Stdout), probeRes.Message)
		return probeRes
	}
	probe := parseRemoteFysingboxProbe(probeRes.Stdout)
	cleanupRemoteTmp := func() {
		if strings.TrimSpace(probe.TmpPath) != "" {
			_ = executeSSH(client, "rm -f "+shellQuote(probe.TmpPath)+" 2>/dev/null || true", 10)
		}
	}

	spec, err := normalizeFysingboxArch(probe.Arch)
	if err != nil {
		cleanupRemoteTmp()
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}

	// 即使远端已存在相同哈希，也先在本地校验内置包完整性，确保部署包随时可用
	asset, err := loadVerifiedLocalFysingboxAsset(spec)
	if err != nil {
		cleanupRemoteTmp()
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}

	stagedTmpPath := ""
	if !strings.EqualFold(probe.CurrentSHA, spec.SHA256) {
		if strings.TrimSpace(probe.TmpPath) == "" {
			return CommandResult{Success: false, ExitCode: -1, Message: "远端未能创建临时文件目录 (/tmp)"}
		}
		payload := asset.rawBytes
		useGzip := false
		if probe.HasGzip {
			payload = asset.gzBytes
			useGzip = true
		}
		uploadCmd := buildFysingboxStreamWriteCommand(probe.TmpPath, useGzip)
		uploadRes := executeSSHWithInput(client, uploadCmd, payload, 300)
		if !uploadRes.Success {
			cleanupRemoteTmp()
			uploadRes.Message = fmt.Sprintf("上传 fysingbox (%s) 内核到远端失败: %s", spec.BinName, firstNonEmpty(strings.TrimSpace(uploadRes.Stderr), strings.TrimSpace(uploadRes.Stdout), uploadRes.Message))
			return uploadRes
		}
		stagedTmpPath = probe.TmpPath
	} else {
		cleanupRemoteTmp()
	}

	deployScript := buildFysingboxDeployScript(stagedTmpPath, spec)
	res := executeSSH(client, s.wrapRootCommand(vps, deployScript), 900)
	if res.Success {
		if stagedTmpPath == "" {
			res.Message = fmt.Sprintf("已校验并激活内置 fysingbox (%s, %s) 内核", FysingboxCoreVersion, spec.Arch)
		} else {
			res.Message = fmt.Sprintf("已成功部署内置 fysingbox (%s, %s) 内核并启动服务", FysingboxCoreVersion, spec.Arch)
		}
	} else if res.Message == "" {
		res.Message = "部署 fysingbox 内核失败，请查看部署输出日志"
	}
	return res
}
