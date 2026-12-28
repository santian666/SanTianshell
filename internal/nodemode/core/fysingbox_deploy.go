package core

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	FysingboxCoreVersion       = "1.14.8-fysingbox-1.9.0"
	FysingboxReleaseLatestBase = "https://github.com/santian666/SanTianshell/releases/latest/download"
	FysingboxGitRawBaseURL     = "https://raw.githubusercontent.com/santian666/SanTianshell/main/kernel/fysingbox"
	FysingboxMirrorPrefix      = "https://gh-proxy.com/"
	FysingboxLinuxAMD64SHA     = "a24d36ec0cc3ad9dad542b951fb08c6597e364608b513e6453a82364aa947970"
	FysingboxLinuxARM64SHA     = "c8cf77a0a1295f143729d540f4c033cc057acf31f086f58e7473b78942b836a4"
)

var (
	FysingboxReleaseAssetTag  = "v0.1.78"
	FysingboxReleaseBaseURL   = "https://github.com/santian666/SanTianshell/releases/download/" + FysingboxReleaseAssetTag
	FysingboxGitTagRawBaseURL = "https://raw.githubusercontent.com/santian666/SanTianshell/" + FysingboxReleaseAssetTag + "/kernel/fysingbox"
)

// SetReleaseAssetTag syncs the release asset tag from root version.json at startup.
func SetReleaseAssetTag(tag string) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return
	}
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	FysingboxReleaseAssetTag = tag
	FysingboxReleaseBaseURL = "https://github.com/santian666/SanTianshell/releases/download/" + tag
	FysingboxGitTagRawBaseURL = "https://raw.githubusercontent.com/santian666/SanTianshell/" + tag + "/kernel/fysingbox"
}

type DeployProgressEvent struct {
	Alias   string `json:"alias"`
	Percent int    `json:"percent"`
	Stage   string `json:"stage"`
	Log     string `json:"log"`
}

type fysingboxArchSpec struct {
	Arch       string
	GzFileName string
	BinName    string
	SHA256     string
}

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

func fysingboxGitDownloadURLs(spec fysingboxArchSpec) []string {
	latestReleaseURL := FysingboxReleaseLatestBase + "/" + spec.GzFileName
	tagReleaseURL := FysingboxReleaseBaseURL + "/" + spec.GzFileName
	tagRawURL := FysingboxGitTagRawBaseURL + "/" + spec.GzFileName
	mainRawURL := FysingboxGitRawBaseURL + "/" + spec.GzFileName
	return []string{
		latestReleaseURL,
		tagReleaseURL,
		tagRawURL,
		mainRawURL,
		FysingboxMirrorPrefix + tagRawURL,
		"https://ghproxy.net/" + tagRawURL,
		"https://ghfast.top/" + mainRawURL,
	}
}

type remoteFysingboxProbe struct {
	Arch       string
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
		`cur_sha=""`,
		`if [ -f /etc/sing-box/bin/sing-box ] && command -v sha256sum >/dev/null 2>&1; then`,
		`  cur_sha=$(sha256sum /etc/sing-box/bin/sing-box 2>/dev/null | awk '{print $1}' || true)`,
		`fi`,
		`echo "CURRENT_SHA=$cur_sha"`,
		`stage_dir="/tmp"`,
		`if [ -d /var/tmp ] && [ -w /var/tmp ]; then`,
		`  vt_avail=$(df -Pk /var/tmp 2>/dev/null | awk 'NR==2 {print $4}' || echo 0)`,
		`  tm_avail=$(df -Pk /tmp 2>/dev/null | awk 'NR==2 {print $4}' || echo 0)`,
		`  case "$vt_avail" in ''|*[!0-9]*) vt_avail=0 ;; esac`,
		`  case "$tm_avail" in ''|*[!0-9]*) tm_avail=0 ;; esac`,
		`  if [ "$vt_avail" -ge "$tm_avail" ] || [ "$tm_avail" -lt 153600 ]; then`,
		`    stage_dir="/var/tmp"`,
		`  fi`,
		`fi`,
		`tmp_bin=$(mktemp "${stage_dir}/santianshell-fysingbox.XXXXXX")`,
		`chmod 600 "$tmp_bin" 2>/dev/null || true`,
		`echo "TMP_PATH=$tmp_bin"`,
	}, "\n")
}

func remoteFysingboxGitPullCommand(remoteTmpPath string, spec fysingboxArchSpec) string {
	urls := fysingboxGitDownloadURLs(spec)
	var quotedURLs []string
	for _, u := range urls {
		quotedURLs = append(quotedURLs, shellQuote(u))
	}
	return fmt.Sprintf(`
set -e
dst=%s
want_sha=%s
diag_log=""

if [ -f /etc/resolv.conf ]; then
  if grep -q '10\.20\.30\.40' /etc/resolv.conf 2>/dev/null || ! grep -Eq '^[[:space:]]*nameserver[[:space:]]+' /etc/resolv.conf 2>/dev/null; then
    cp -f /etc/resolv.conf /etc/resolv.conf.santianshell.bak 2>/dev/null || true
    printf 'nameserver 1.1.1.1\nnameserver 8.8.8.8\n' > /etc/resolv.conf 2>/dev/null || true
  elif command -v getent >/dev/null 2>&1 && ! getent hosts github.com >/dev/null 2>&1 && ! getent hosts raw.githubusercontent.com >/dev/null 2>&1; then
    printf '\nnameserver 1.1.1.1\nnameserver 8.8.8.8\n' >> /etc/resolv.conf 2>/dev/null || true
  fi
fi

if ! command -v gzip >/dev/null 2>&1 || (! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1); then
  if command -v apt-get >/dev/null 2>&1; then
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::http::Timeout=8 -o Acquire::https::Timeout=8 update -qq >/dev/null 2>&1 || true
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::http::Timeout=8 -o Acquire::https::Timeout=8 install -y -qq curl gzip ca-certificates >/dev/null 2>&1 || true
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q curl gzip ca-certificates >/dev/null 2>&1 || true
  elif command -v yum >/dev/null 2>&1; then
    yum install -y -q curl gzip ca-certificates >/dev/null 2>&1 || true
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache curl gzip ca-certificates >/dev/null 2>&1 || true
  fi
fi

stream_verify() {
  u="$1"
  mode="$2"
  rm -f "$dst" 2>/dev/null || true
  err_file="${dst}.err"
  rm -f "$err_file" 2>/dev/null || true
  if command -v curl >/dev/null 2>&1; then
    if [ "$mode" = "ipv4" ]; then
      (curl -4 -fsSL --connect-timeout 6 --max-time 90 -H 'Cache-Control: no-cache' "$u" 2>"$err_file" || true) | gzip -dc > "$dst" 2>>"$err_file" || true
    else
      (curl -fsSL --connect-timeout 6 --max-time 90 -H 'Cache-Control: no-cache' "$u" 2>"$err_file" || true) | gzip -dc > "$dst" 2>>"$err_file" || true
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ "$mode" = "ipv4" ]; then
      (wget -4 --no-cache -q --timeout=60 -O- "$u" 2>"$err_file" || true) | gzip -dc > "$dst" 2>>"$err_file" || true
    else
      (wget --no-cache -q --timeout=60 -O- "$u" 2>"$err_file" || true) | gzip -dc > "$dst" 2>>"$err_file" || true
    fi
  else
    rm -f "$err_file" 2>/dev/null || true
    diag_log="${diag_log}[missing curl/wget] "
    return 1
  fi
  err_msg=$(tr '\n' ' ' < "$err_file" 2>/dev/null | cut -c1-160 || true)
  rm -f "$err_file" 2>/dev/null || true
  if [ ! -s "$dst" ]; then
    diag_log="${diag_log}[${mode} ${u}: empty/${err_msg:-download_failed}] "
    return 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum "$dst" 2>/dev/null | awk '{print $1}' || true)
    if [ "$got" != "$want_sha" ]; then
      sz=$(wc -c < "$dst" 2>/dev/null || echo 0)
      diag_log="${diag_log}[${mode} ${u}: sha_mismatch got=${got:-none} size=${sz}] "
      rm -f "$dst" 2>/dev/null || true
      return 1
    fi
  fi
  chmod 0755 "$dst"
  return 0
}

try_pull() {
  u="$1"
  if stream_verify "$u" "auto"; then
    return 0
  fi
  if stream_verify "$u" "ipv4"; then
    return 0
  fi
  return 1
}

pulled=0
for u in %s; do
  if try_pull "$u"; then
    pulled=1
    echo "PULL_SOURCE=$u"
    break
  fi
done

if [ "$pulled" -eq 1 ]; then
  echo "PREFETCH_OK=1"
else
  rm -f "$dst" 2>/dev/null || true
  free_mb=$(df -Pm "$(dirname "$dst")" 2>/dev/null | awk 'NR==2 {print $4}' || echo "?")
  echo "远端无法从 GitHub / Git 镜像源拉取 fysingbox 内核包或 SHA256 校验未通过 (可用空间=${free_mb}MB; 诊断=${diag_log})" >&2
  exit 1
fi
`, shellQuote(remoteTmpPath), shellQuote(strings.ToLower(spec.SHA256)), strings.Join(quotedURLs, " "))
}

func remoteFysingboxStdinReceiveCommand(remoteTmpPath string, spec fysingboxArchSpec) string {
	return fmt.Sprintf(`set -e
dst=%s
want_sha=%s
rm -f "$dst" 2>/dev/null || true
gzip -dc > "$dst"
[ -s "$dst" ]
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$dst" 2>/dev/null | awk '{print $1}' || true)
  if [ "$got" != "$want_sha" ]; then
    rm -f "$dst" 2>/dev/null || true
    echo "SSH 流式传输 SHA256 校验不一致: 期望 $want_sha，实际 $got" >&2
    exit 1
  fi
fi
chmod 0755 "$dst"
echo "RELAY_OK=1"
`, shellQuote(remoteTmpPath), shellQuote(strings.ToLower(spec.SHA256)))
}

func verifyGzippedFysingboxSHA256(gzBytes []byte, wantSHA string) error {
	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return fmt.Errorf("gzip 格式校验失败: %w", err)
	}
	defer zr.Close()
	h := sha256.New()
	if _, err := io.Copy(h, zr); err != nil {
		return fmt.Errorf("gzip 解压校验失败: %w", err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, wantSHA) {
		return fmt.Errorf("SHA256 校验不匹配: 期望 %s，实际 %s", wantSHA, got)
	}
	return nil
}

func localFysingboxSearchPaths(spec fysingboxArchSpec) []string {
	var paths []string
	cacheDir := filepath.Join(os.TempDir(), "santianshell-fysingbox-cache")
	paths = append(paths, filepath.Join(cacheDir, strings.ToLower(spec.SHA256)+".gz"))
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		paths = append(paths,
			filepath.Join(exeDir, "kernel", "fysingbox", spec.GzFileName),
			filepath.Join(exeDir, "..", "..", "kernel", "fysingbox", spec.GzFileName),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		paths = append(paths, filepath.Join(wd, "kernel", "fysingbox", spec.GzFileName))
	}
	return paths
}

func fetchFysingboxGzToLocalCache(spec fysingboxArchSpec, customURLs []string) ([]byte, string, error) {
	for _, p := range localFysingboxSearchPaths(spec) {
		if data, err := os.ReadFile(p); err == nil && len(data) > 0 {
			if verifyGzippedFysingboxSHA256(data, spec.SHA256) == nil {
				return data, "local-cache:" + filepath.Base(p), nil
			}
		}
	}

	urls := customURLs
	if len(urls) == 0 {
		urls = fysingboxGitDownloadURLs(spec)
	}

	transports := []*http.Transport{
		{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 20 * time.Second},
		{Proxy: nil, ResponseHeaderTimeout: 20 * time.Second},
	}

	var errs []string
	for _, tr := range transports {
		httpClient := &http.Client{Transport: tr, Timeout: 120 * time.Second}
		for _, u := range urls {
			req, reqErr := http.NewRequest(http.MethodGet, u, nil)
			if reqErr != nil {
				continue
			}
			req.Header.Set("Cache-Control", "no-cache")
			req.Header.Set("User-Agent", "SanTianShell-FysingboxFetcher/1.0")
			resp, doErr := httpClient.Do(req)
			if doErr != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", u, doErr))
				continue
			}
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 120<<20))
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || readErr != nil {
				errs = append(errs, fmt.Sprintf("%s: HTTP %d (%v)", u, resp.StatusCode, readErr))
				continue
			}
			if vErr := verifyGzippedFysingboxSHA256(body, spec.SHA256); vErr != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", u, vErr))
				continue
			}
			cacheDir := filepath.Join(os.TempDir(), "santianshell-fysingbox-cache")
			_ = os.MkdirAll(cacheDir, 0o755)
			cacheFile := filepath.Join(cacheDir, strings.ToLower(spec.SHA256)+".gz")
			_ = os.WriteFile(cacheFile, body, 0o644)
			return body, u, nil
		}
	}
	if len(errs) > 4 {
		errs = errs[:4]
	}
	return nil, "", fmt.Errorf("本机从 GitHub 拉取内核兜底也未成功: %s", strings.Join(errs, "; "))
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
      DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::http::Timeout=8 -o Acquire::https::Timeout=8 update -qq >/dev/null 2>&1 || true
      DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::http::Timeout=8 -o Acquire::https::Timeout=8 install -y -qq jq curl ca-certificates >/dev/null 2>&1 || true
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

# 仅在全新机器（尚未安装 sb 与 sing-box）时初始化 233boy 管理脚本环境；已有环境的机器零等待直接原地升级内核
if [ -z "$sb_path" ] && [ ! -x /etc/sing-box/bin/sing-box ]; then
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout 10 --max-time 45 "$install_url" -o "$tmp_file" || curl -fsSL --connect-timeout 10 --max-time 45 "$install_mirror_url" -o "$tmp_file" || true
  elif command -v wget >/dev/null 2>&1; then
    wget -q --timeout=25 -O "$tmp_file" "$install_url" || wget -q --timeout=25 -O "$tmp_file" "$install_mirror_url" || true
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

  echo "[STEP 1/4] 校验 fysingbox 内核版本与配置兼容性..."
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

if command -v sysctl >/dev/null 2>&1; then
  cur_cc=$(sysctl -n net.ipv4.tcp_congestion_control 2>/dev/null || true)
  cur_qd=$(sysctl -n net.core.default_qdisc 2>/dev/null || true)
  if [ "$cur_cc" != "bbr" ] || [ "$cur_qd" != "fq" ]; then
    mkdir -p /etc/sysctl.d 2>/dev/null || true
    printf 'net.core.default_qdisc=fq\nnet.ipv4.tcp_congestion_control=bbr\n' > /etc/sysctl.d/99-santianshell-bbr.conf 2>/dev/null || true
    sysctl -w net.core.default_qdisc=fq >/dev/null 2>&1 || true
    sysctl -w net.ipv4.tcp_congestion_control=bbr >/dev/null 2>&1 || true
  fi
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
  is_up=0
  for _try in 1 2 3 4 5 6 7 8; do
    if [ "$(systemctl is-active sing-box 2>/dev/null || true)" = "active" ]; then
      is_up=1
      break
    fi
    sleep 0.25
  done
  if [ "$is_up" -ne 1 ]; then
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

func (s *Service) DeploySingboxWithProgress(alias string, onProgress func(DeployProgressEvent)) CommandResult {
	var logs []string
	emit := func(percent int, stage string, logLine string) {
		if logLine != "" {
			logs = append(logs, fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), logLine))
		}
		if onProgress != nil {
			onProgress(DeployProgressEvent{
				Alias:   alias,
				Percent: percent,
				Stage:   stage,
				Log:     strings.Join(logs, "\n"),
			})
		}
	}

	vps, err := s.getVPS(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}

	emit(10, "正在建立 SSH 连接...", fmt.Sprintf("正在连接 %s (%s:%d)...", vps.Alias, vps.Address, vps.Port))
	client, release, err := s.acquireSSH(vps, 60)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: "SSH 连接失败: " + err.Error()}
	}
	defer release()

	emit(20, "正在识别服务器 CPU 架构与现有内核...", "SSH 已连接，正在检测服务器架构与现有内核指纹...")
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

	stagedTmpPath := ""
	if strings.EqualFold(probe.CurrentSHA, spec.SHA256) {
		cleanupRemoteTmp()
		emit(65, "远端已是最新 fysingbox 内核，跳过拉取", fmt.Sprintf("检测到远端已是 fysingbox (%s, linux-%s)，跳过内核下载。", FysingboxCoreVersion, spec.Arch))
	} else {
		if strings.TrimSpace(probe.TmpPath) == "" {
			return CommandResult{Success: false, ExitCode: -1, Message: "远端未能创建临时文件目录 (/tmp)"}
		}
		emit(35, "正在由服务器直接从 Git 仓库高速拉取 fysingbox 内核...", fmt.Sprintf("架构 linux-%s：正在由远程服务器直接从 Git 仓库拉取 %s 并校验 SHA256...", spec.Arch, spec.GzFileName))
		pullCmd := s.wrapRootCommand(vps, remoteFysingboxGitPullCommand(probe.TmpPath, spec))
		pullRes := executeSSH(client, pullCmd, 180)
		if !pullRes.Success || !strings.Contains(pullRes.Stdout, "PREFETCH_OK=1") {
			remoteDiag := firstNonEmpty(strings.TrimSpace(pullRes.Stderr), strings.TrimSpace(pullRes.Stdout), pullRes.Message)
			emit(50, "远端直拉受限，正在由本机从 Git 拉取内核并经 SSH 流式下发...", fmt.Sprintf("远端直连 GitHub 受限（%s），正在自动切换本机拉取 Git 内核并通过 SSH 流式传输至服务器...", remoteDiag))
			gzBytes, srcDesc, fetchErr := fetchFysingboxGzToLocalCache(spec, nil)
			if fetchErr != nil {
				cleanupRemoteTmp()
				pullRes.Success = false
				pullRes.Message = fmt.Sprintf("从 Git 仓库拉取 fysingbox 内核失败: %s；且%v", remoteDiag, fetchErr)
				return pullRes
			}
			emit(60, "本机已获取校验通过的 Git 内核包，正在经 SSH 流式解压传输...", fmt.Sprintf("本机已获取内核包 (%s, %.1f MB)，正在经 SSH 流式解压并校验 SHA256...", srcDesc, float64(len(gzBytes))/(1024*1024)))
			relayRes := executeSSHWithInput(client, remoteFysingboxStdinReceiveCommand(probe.TmpPath, spec), gzBytes, 240)
			if !relayRes.Success || !strings.Contains(relayRes.Stdout, "RELAY_OK=1") {
				cleanupRemoteTmp()
				relayDiag := firstNonEmpty(strings.TrimSpace(relayRes.Stderr), strings.TrimSpace(relayRes.Stdout), relayRes.Message)
				relayRes.Success = false
				relayRes.Message = fmt.Sprintf("远端直拉受限（%s），且经 SSH 流式传输内核失败: %s", remoteDiag, relayDiag)
				return relayRes
			}
			stagedTmpPath = probe.TmpPath
			emit(70, "经 SSH 流式传输并校验 SHA256 成功", "内核经 SSH 流式解压完成，远端 SHA256 校验完全一致。")
		} else {
			stagedTmpPath = probe.TmpPath
			emit(70, "Git 内核拉取并校验 SHA256 成功", "Git 仓库拉取完成，SHA256 校验完全一致。")
		}
	}

	emit(80, "正在校验配置并原子切换 fysingbox 内核...", "正在执行 sing-box check 配置预检、备份原内核并重启服务...")
	deployScript := buildFysingboxDeployScript(stagedTmpPath, spec)
	res := executeSSH(client, s.wrapRootCommand(vps, deployScript), 600)
	if res.Success {
		emit(100, "部署完成，服务运行正常", fmt.Sprintf("fysingbox (%s) 部署完成并验证 active。", FysingboxCoreVersion))
		if stagedTmpPath == "" {
			res.Message = fmt.Sprintf("已校验并激活 fysingbox (%s, %s) 内核", FysingboxCoreVersion, spec.Arch)
		} else {
			res.Message = fmt.Sprintf("已从 Git 拉取并部署 fysingbox (%s, %s) 内核", FysingboxCoreVersion, spec.Arch)
		}
	} else if res.Message == "" {
		res.Message = "部署 fysingbox 内核失败，请查看部署输出日志"
	}
	return res
}

func (s *Service) deployFysingbox(alias string) CommandResult {
	return s.DeploySingboxWithProgress(alias, nil)
}
