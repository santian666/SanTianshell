package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	portLimitInstallURL           = "https://raw.githubusercontent.com/santian666/portlimit/main/scripts/install.sh"
	portLimitReleaseDownloadBase  = "https://github.com/santian666/portlimit/releases/latest/download"
	portLimitSocketPath           = "/run/portlimit/portlimit.sock"
	portLimitBinaryPath           = "/usr/local/bin/portlimit"
	portLimitRecommendedVersion   = "1.0.7"
	portLimitMinNonZeroBps        = 10 * 1_000
	portLimitMaxRateBps           = 100 * 1_000_000_000
	portLimitMaxRangeOverrideSpan = 2000
)

type PortLimitConfig struct {
	Enabled        bool              `json:"enabled"`
	PortMin        uint16            `json:"port_min"`
	PortMax        uint16            `json:"port_max"`
	DefaultRateBps uint64            `json:"default_rate_bps"`
	DisplayUnit    string            `json:"display_unit"`
	Direction      string            `json:"direction"`
	Mode           string            `json:"mode"`
	HorizonMs      uint32            `json:"horizon_ms"`
	PortOverrides  map[string]uint64 `json:"port_overrides"`
	WhitelistPorts []uint16          `json:"whitelist_ports"`
	Interfaces     []string          `json:"interfaces,omitempty"`
}

type PortLimitNICAttachment struct {
	Name       string `json:"name"`
	Index      int    `json:"index"`
	RootQdisc  string `json:"root_qdisc"`
	EgressMode string `json:"egress_mode"`
	ECNActive  bool   `json:"ecn_active"`
	Attached   bool   `json:"attached"`
}

type PortLimitEngineInfo struct {
	Backend      string                   `json:"backend"`
	EDTSupported bool                     `json:"edt_supported"`
	ECNSupported bool                     `json:"ecn_supported"`
	FallbackNote string                   `json:"fallback_note,omitempty"`
	Attachments  []PortLimitNICAttachment `json:"attachments"`
}

type PortLimitPortView struct {
	Port          uint16 `json:"port"`
	TCP           bool   `json:"tcp"`
	UDP           bool   `json:"udp"`
	Listening     bool   `json:"listening"`
	CustomOverride bool  `json:"custom_override"`
	Whitelisted   bool   `json:"whitelisted"`
	SSHProtected  bool   `json:"ssh_protected"`
	EffectiveRate uint64 `json:"effective_rate_bps"`
	TxRateBps     uint64 `json:"tx_rate_bps"`
	RxRateBps     uint64 `json:"rx_rate_bps"`
	EgressBytes   uint64 `json:"egress_bytes"`
	IngressBytes  uint64 `json:"ingress_bytes"`
	EgressDrops   uint64 `json:"egress_drops"`
	IngressDrops  uint64 `json:"ingress_drops"`
	EgressECN     uint64 `json:"egress_ecn"`
	IngressECN    uint64 `json:"ingress_ecn"`
}

type PortLimitStatus struct {
	Version           string              `json:"version"`
	UptimeSeconds     int64               `json:"uptime_seconds"`
	Config            *PortLimitConfig    `json:"config"`
	Engine            PortLimitEngineInfo `json:"engine"`
	ActiveLimitedCnt  int                 `json:"active_limited_count"`
	ListeningInRange  int                 `json:"listening_in_range"`
	TotalTxRateBps    uint64              `json:"total_tx_rate_bps"`
	TotalRxRateBps    uint64              `json:"total_rx_rate_bps"`
	SSHProtectedPorts []uint16            `json:"ssh_protected_ports"`
	Ports             []PortLimitPortView `json:"ports"`
	MemAllocBytes     uint64              `json:"mem_alloc_bytes"`
	Goroutines        int                 `json:"goroutines"`
}

type PortLimitNICInfo struct {
	Name       string `json:"name"`
	Index      int    `json:"index"`
	MTU        int    `json:"mtu"`
	RootQdisc  string `json:"root_qdisc"`
	SupportsFQ bool   `json:"supports_fq"`
	IPCount    int    `json:"ip_count"`
}

type PortLimitSystemInfo struct {
	KernelVersion     string             `json:"kernel_version"`
	CongestionControl string             `json:"congestion_control"`
	DefaultQdisc      string             `json:"default_qdisc"`
	SingBoxRunning    bool               `json:"singbox_running"`
	SSHProtectedPorts []uint16           `json:"ssh_protected_ports"`
	NICs              []PortLimitNICInfo `json:"nics"`
}

type PortLimitDiagnostics struct {
	Version       string              `json:"version"`
	UptimeSeconds int64               `json:"uptime_seconds"`
	Engine        PortLimitEngineInfo `json:"engine"`
	System        PortLimitSystemInfo `json:"system"`
	MemAllocBytes uint64              `json:"mem_alloc_bytes"`
	MemSysBytes   uint64              `json:"mem_sys_bytes"`
	Goroutines    int                 `json:"goroutines"`
	LastError     string              `json:"last_error,omitempty"`
}

type PortLimitState struct {
	Success       bool             `json:"success"`
	Alias         string           `json:"alias"`
	State         string           `json:"state"` // "running" | "stopped" | "not_installed" | "error"
	Installed     bool             `json:"installed"`
	ServiceActive bool             `json:"serviceActive"`
	Message       string           `json:"message,omitempty"`
	Output        string           `json:"output,omitempty"`
	Status        *PortLimitStatus `json:"status,omitempty"`
}

type PortLimitActionRequest struct {
	Action      string `json:"action"`
	Port        uint16 `json:"port,omitempty"`
	PortStart   uint16 `json:"port_start,omitempty"`
	PortEnd     uint16 `json:"port_end,omitempty"`
	RateBps     uint64 `json:"rate_bps,omitempty"`
	RateText    string `json:"rate_text,omitempty"`
	DefaultUnit string `json:"default_unit,omitempty"`
	Unit        string `json:"unit,omitempty"`
	Direction   string `json:"direction,omitempty"`
	Mode        string `json:"mode,omitempty"`
}

type portLimitIPCWireRequest struct {
	Action    string `json:"action"`
	Port      uint16 `json:"port,omitempty"`
	PortStart uint16 `json:"port_start,omitempty"`
	PortEnd   uint16 `json:"port_end,omitempty"`
	RateBps   uint64 `json:"rate_bps,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Direction string `json:"direction,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

type PortLimitActionResponse struct {
	OK          bool                  `json:"ok"`
	Message     string                `json:"message,omitempty"`
	Error       string                `json:"error,omitempty"`
	Status      *PortLimitStatus      `json:"status,omitempty"`
	Diagnostics *PortLimitDiagnostics `json:"diagnostics,omitempty"`
}

var allowedPortLimitActions = map[string]bool{
	"status":              true,
	"diagnostics":         true,
	"apply_global":        true,
	"pause":               true,
	"resume":              true,
	"set_port":            true,
	"set_range":           true,
	"clear_port":          true,
	"clear_all_overrides": true,
	"set_default":         true,
	"set_unit":            true,
	"set_direction":       true,
	"set_mode":            true,
	"set_port_bounds":     true,
	"add_whitelist":       true,
	"remove_whitelist":    true,
}

// ParsePortLimitSpeed parses user-entered rates like "30", "30Mbps", "10MB/s", "500KB/s", "0".
func ParsePortLimitSpeed(raw string, defaultUnit string) (uint64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("速率不能为空")
	}
	lower := strings.ToLower(strings.ReplaceAll(s, " ", ""))
	if lower == "0" || lower == "unlimited" || lower == "off" || lower == "none" || lower == "不限速" {
		return 0, nil
	}
	idx := 0
	dotSeen := false
	for idx < len(lower) {
		ch := lower[idx]
		if ch >= '0' && ch <= '9' {
			idx++
		} else if ch == '.' && !dotSeen {
			dotSeen = true
			idx++
		} else {
			break
		}
	}
	if idx == 0 {
		return 0, fmt.Errorf("无效的速率格式: %q（示例: 30, 30Mbps, 10MB/s, 0）", raw)
	}
	val, err := strconv.ParseFloat(lower[:idx], 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0, fmt.Errorf("无效的速率数值: %q", raw)
	}
	if val == 0 {
		return 0, nil
	}
	unit := lower[idx:]
	var mult float64
	switch unit {
	case "":
		if strings.EqualFold(strings.TrimSpace(defaultUnit), "MB/s") {
			mult = 1_000_000
		} else {
			mult = 125_000
		}
	case "b", "b/s":
		mult = 1
	case "kb", "kb/s", "k/s", "k":
		mult = 1_000
	case "kbps", "kbit", "kbit/s":
		mult = 125
	case "mb", "mb/s", "m/s", "m":
		mult = 1_000_000
	case "mbps", "mbit", "mbit/s":
		mult = 125_000
	case "gb", "gb/s", "g/s", "g":
		mult = 1_000_000_000
	case "gbps", "gbit", "gbit/s":
		mult = 125_000_000
	default:
		return 0, fmt.Errorf("不支持的单位 %q（支持: Mbps, MB/s, KB/s, GB/s）", raw[idx:])
	}
	bps := uint64(math.Round(val * mult))
	if bps < portLimitMinNonZeroBps {
		return 0, fmt.Errorf("限速值过低，最低非零限速为 10 KB/s（输入 0 表示不限速）")
	}
	if bps > portLimitMaxRateBps {
		return 0, errors.New("限速值过高，最大支持 100 GB/s")
	}
	return bps, nil
}

func buildPortLimitWireRequest(req PortLimitActionRequest) (portLimitIPCWireRequest, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !allowedPortLimitActions[action] {
		return portLimitIPCWireRequest{}, fmt.Errorf("不支持的 PortLimit 操作: %s", req.Action)
	}
	wire := portLimitIPCWireRequest{
		Action:    action,
		Port:      req.Port,
		PortStart: req.PortStart,
		PortEnd:   req.PortEnd,
		RateBps:   req.RateBps,
		Unit:      strings.TrimSpace(req.Unit),
		Direction: strings.TrimSpace(req.Direction),
		Mode:      strings.TrimSpace(req.Mode),
	}
	if strings.TrimSpace(req.RateText) != "" {
		bps, err := ParsePortLimitSpeed(req.RateText, req.DefaultUnit)
		if err != nil {
			return portLimitIPCWireRequest{}, err
		}
		wire.RateBps = bps
	}
	switch action {
	case "set_port", "add_whitelist", "remove_whitelist":
		if wire.Port == 0 {
			return portLimitIPCWireRequest{}, errors.New("请输入有效的端口号（1-65535）")
		}
	case "set_range":
		if wire.PortStart == 0 || wire.PortEnd == 0 {
			return portLimitIPCWireRequest{}, errors.New("请输入有效的起止端口（1-65535）")
		}
		if wire.PortStart > wire.PortEnd {
			wire.PortStart, wire.PortEnd = wire.PortEnd, wire.PortStart
		}
		if int(wire.PortEnd)-int(wire.PortStart)+1 > portLimitMaxRangeOverrideSpan {
			return portLimitIPCWireRequest{}, fmt.Errorf("单次批量自定义端口段最多支持 %d 个端口；如需控速大范围端口（如 10000-60000），请前往“全局策略与白名单”修改默认端口范围与默认限速", portLimitMaxRangeOverrideSpan)
		}
	case "set_port_bounds":
		if wire.PortStart == 0 || wire.PortEnd == 0 {
			return portLimitIPCWireRequest{}, errors.New("请输入有效的起止端口（1-65535）")
		}
		if wire.PortStart > wire.PortEnd {
			wire.PortStart, wire.PortEnd = wire.PortEnd, wire.PortStart
		}
	case "apply_global":
		if wire.PortStart == 0 {
			wire.PortStart = 10000
		}
		if wire.PortEnd == 0 {
			wire.PortEnd = 60000
		}
		if wire.PortStart > wire.PortEnd {
			wire.PortStart, wire.PortEnd = wire.PortEnd, wire.PortStart
		}
		if wire.Unit != "" && wire.Unit != "Mbps" && wire.Unit != "MB/s" {
			return portLimitIPCWireRequest{}, errors.New("显示单位仅支持 Mbps 或 MB/s")
		}
	case "clear_port":
		if wire.PortStart == 0 && wire.Port == 0 {
			return portLimitIPCWireRequest{}, errors.New("请输入要清除规则的端口或端口段")
		}
	case "set_unit":
		if wire.Unit != "Mbps" && wire.Unit != "MB/s" {
			return portLimitIPCWireRequest{}, errors.New("显示单位仅支持 Mbps 或 MB/s")
		}
	case "set_direction":
		if wire.Direction != "both" && wire.Direction != "egress" && wire.Direction != "ingress" {
			return portLimitIPCWireRequest{}, errors.New("限速方向仅支持 both、egress 或 ingress")
		}
	case "set_mode":
		if wire.Mode != "range" && wire.Mode != "auto" {
			return portLimitIPCWireRequest{}, errors.New("端口发现模式仅支持 range 或 auto")
		}
	}
	return wire, nil
}

func portLimitSocketExchangeSnippet(sockExpr, payloadB64 string) string {
	return fmt.Sprintf(`SOCK=%s; PAYLOAD='%s'
if [ ! -S "$SOCK" ]; then
  echo '{"ok":false,"error":"portlimit 后台服务未运行（socket 不存在）"}'
elif command -v socat >/dev/null 2>&1; then
  printf '%%s' "$PAYLOAD" | base64 -d | socat -t 6 - "UNIX-CONNECT:$SOCK" 2>/dev/null || echo '{"ok":false,"error":"连接 portlimit 后台服务失败"}'
elif command -v python3 >/dev/null 2>&1; then
  python3 - "$SOCK" "$PAYLOAD" <<'PY' || echo '{"ok":false,"error":"连接 portlimit 后台服务失败"}'
import base64, json, socket, sys
sock_path, b64 = sys.argv[1], sys.argv[2]
try:
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(6)
    s.connect(sock_path)
    s.sendall(base64.b64decode(b64))
    chunks = []
    while True:
        data = s.recv(65536)
        if not data:
            break
        chunks.append(data)
    s.close()
    out = b"".join(chunks)
    if out:
        sys.stdout.buffer.write(out)
    else:
        print(json.dumps({"ok": False, "error": "portlimit 返回空响应"}))
except Exception as e:
    print(json.dumps({"ok": False, "error": str(e)}))
PY
elif command -v perl >/dev/null 2>&1; then
  perl -MIO::Socket::UNIX -MMIME::Base64 -e 'my $s=IO::Socket::UNIX->new(Type=>SOCK_STREAM(),Peer=>$ARGV[0]) or do { print "{\"ok\":false,\"error\":\"$!\"}\n"; exit 0; }; print $s decode_base64($ARGV[1]); local $/; my $r=<$s>; print(defined($r)&&length($r)?$r:"{\"ok\":false,\"error\":\"empty\"}\n");' "$SOCK" "$PAYLOAD"
elif command -v nc >/dev/null 2>&1; then
  printf '%%s' "$PAYLOAD" | base64 -d | nc -U -w 6 "$SOCK" 2>/dev/null || echo '{"ok":false,"error":"连接 portlimit 后台服务失败"}'
else
  echo '{"ok":false,"error":"VPS 缺少 python3/socat/perl/nc，无法连接 portlimit Unix Socket"}'
fi`, sockExpr, payloadB64)
}

// buildPortLimitIPCCommand constructs a shell-safe command to send a single JSON-line IPC request
// to /run/portlimit/portlimit.sock using python3, socat, perl, or nc -U.
func buildPortLimitIPCCommand(reqJSON []byte) string {
	b64 := base64.StdEncoding.EncodeToString(append(reqJSON, '\n'))
	return portLimitSocketExchangeSnippet(portLimitSocketPath, b64)
}

func buildPortLimitProbeCommand() string {
	statusB64 := base64.StdEncoding.EncodeToString([]byte("{\"action\":\"status\"}\n"))
	return fmt.Sprintf(`INSTALLED=0
if [ -x %s ]; then INSTALLED=1; fi
SOCK_OK=0
if [ -S %s ]; then SOCK_OK=1; fi
ACTIVE=0
if [ "$SOCK_OK" = "1" ]; then
  ACTIVE=1
elif [ "$INSTALLED" = "1" ] && command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet portlimit.service 2>/dev/null; then
  ACTIVE=1
fi
printf '__PL_META__installed=%%s;active=%%s;sock=%%s\n' "$INSTALLED" "$ACTIVE" "$SOCK_OK"
if [ "$SOCK_OK" = "1" ]; then
  printf '__PL_JSON__'
  %s
fi`, portLimitBinaryPath, portLimitSocketPath, portLimitSocketExchangeSnippet(portLimitSocketPath, statusB64))
}

func parsePortLimitProbeOutput(alias, stdout string) PortLimitState {
	result := PortLimitState{
		Success: true,
		Alias:   alias,
		State:   "not_installed",
	}
	var sockOK bool
	var jsonPayload string
	for _, line := range strings.Split(stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "__PL_META__") {
			meta := strings.TrimPrefix(trimmed, "__PL_META__")
			for _, part := range strings.Split(meta, ";") {
				kv := strings.SplitN(part, "=", 2)
				if len(kv) != 2 {
					continue
				}
				switch kv[0] {
				case "installed":
					result.Installed = kv[1] == "1"
				case "active":
					result.ServiceActive = kv[1] == "1"
				case "sock":
					sockOK = kv[1] == "1"
				}
			}
		} else if strings.HasPrefix(trimmed, "__PL_JSON__") {
			jsonPayload = strings.TrimSpace(strings.TrimPrefix(trimmed, "__PL_JSON__"))
		}
	}

	if jsonPayload != "" {
		var resp PortLimitActionResponse
		if err := json.Unmarshal([]byte(jsonPayload), &resp); err != nil {
			result.Success = false
			result.State = "error"
			result.Message = fmt.Sprintf("解析 PortLimit 状态失败: %v", err)
			return result
		}
		if !resp.OK || resp.Status == nil {
			result.Installed = true
			if result.ServiceActive {
				result.State = "error"
			} else {
				result.State = "stopped"
			}
			result.Message = firstNonEmpty(resp.Error, "PortLimit 后台服务暂未响应")
			return result
		}
		result.Installed = true
		result.ServiceActive = true
		result.State = "running"
		result.Status = resp.Status
		result.Message = "运行中"
		return result
	}

	if !result.Installed {
		result.State = "not_installed"
		result.Message = "当前 VPS 尚未安装 PortLimit"
		return result
	}
	if !result.ServiceActive || !sockOK {
		result.State = "stopped"
		result.Message = "PortLimit 已安装，但后台服务未运行"
		return result
	}
	result.State = "error"
	result.Message = "PortLimit 状态返回为空"
	return result
}

func (s *Service) runPortLimitSSHCommand(alias string, command string, timeoutSeconds int) CommandResult {
	vps, err := s.getVPS(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	client, release, err := s.acquireInteractiveSSH(vps, timeoutSeconds)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	defer release()
	posixCmd := "sh -c '" + strings.ReplaceAll(command, "'", `'\''`) + "'"
	return executeSSH(client, s.wrapRootCommand(vps, posixCmd), timeoutSeconds)
}

func (s *Service) GetPortLimitState(alias string) PortLimitState {
	cmdRes := s.runPortLimitSSHCommand(alias, buildPortLimitProbeCommand(), 20)
	if !cmdRes.Success && strings.TrimSpace(cmdRes.Stdout) == "" {
		return PortLimitState{
			Success: false,
			Alias:   alias,
			State:   "error",
			Message: firstNonEmpty(cmdRes.Message, cmdRes.Stderr, "SSH 连接或检测失败"),
		}
	}
	return parsePortLimitProbeOutput(alias, cmdRes.Stdout)
}

func portLimitBinaryDownloadURLs(goarch string) []string {
	binName := "portlimit-linux-" + goarch
	direct := portLimitReleaseDownloadBase + "/" + binName
	return []string{
		direct,
		"https://gh-proxy.com/" + direct,
		"https://ghproxy.net/" + direct,
	}
}

func normalizePortLimitArch(unameArch string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(unameArch)) {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("暂不支持的 CPU 架构: %s", strings.TrimSpace(unameArch))
	}
}

func portLimitPreInstallSetupShell() string {
	return `mkdir -p /etc/portlimit
if [ ! -f /etc/portlimit/config.json ]; then
  cat > /etc/portlimit/config.json <<'EOF'
{
  "enabled": true,
  "port_min": 10000,
  "port_max": 60000,
  "default_rate_bps": 0,
  "display_unit": "Mbps",
  "direction": "both",
  "mode": "range",
  "horizon_ms": 250,
  "port_overrides": {},
  "whitelist_ports": []
}
EOF
fi
if command -v sysctl >/dev/null 2>&1; then
  cur_cc=$(sysctl -n net.ipv4.tcp_congestion_control 2>/dev/null || true)
  cur_qd=$(sysctl -n net.core.default_qdisc 2>/dev/null || true)
  if [ "$cur_cc" = "bbr" ] && [ "$cur_qd" != "fq" ]; then
    mkdir -p /etc/sysctl.d 2>/dev/null || true
    printf 'net.core.default_qdisc=fq\nnet.ipv4.tcp_congestion_control=bbr\n' > /etc/sysctl.d/99-santianshell-bbr.conf 2>/dev/null || true
    sysctl -w net.core.default_qdisc=fq >/dev/null 2>&1 || true
  fi
fi`
}

func buildPortLimitDeployCommand() string {
	// 仅在首次安装（不存在 /etc/portlimit/config.json）时写入默认不限速配置；
	// 已安装机器（重装或升级）完整保留原有端口范围、默认速率、独立规则与白名单。
	// 直接从 GitHub Release 与多镜像拉取预编译二进制并强校验 ELF 头（严禁 curl | bash 无 pipefail 吞掉 503 错误）。
	return fmt.Sprintf(`set -e
%s

raw_arch=$(uname -m 2>/dev/null || echo unknown)
echo "REMOTE_ARCH=${raw_arch}"
case "$raw_arch" in
  x86_64|amd64) goarch="amd64" ;;
  aarch64|arm64) goarch="arm64" ;;
  *)
    echo "暂不支持的 CPU 架构: ${raw_arch}" >&2
    exit 1
    ;;
esac

if [ -f /etc/resolv.conf ]; then
  if grep -q '10\.20\.30\.40' /etc/resolv.conf 2>/dev/null || ! grep -Eq '^[[:space:]]*nameserver[[:space:]]+' /etc/resolv.conf 2>/dev/null; then
    cp -f /etc/resolv.conf /etc/resolv.conf.santianshell.bak 2>/dev/null || true
    printf 'nameserver 1.1.1.1\nnameserver 8.8.8.8\n' > /etc/resolv.conf 2>/dev/null || true
  elif command -v getent >/dev/null 2>&1 && ! getent hosts github.com >/dev/null 2>&1 && ! getent hosts raw.githubusercontent.com >/dev/null 2>&1; then
    printf '\nnameserver 1.1.1.1\nnameserver 8.8.8.8\n' >> /etc/resolv.conf 2>/dev/null || true
  fi
fi

if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::http::Timeout=8 -o Acquire::https::Timeout=8 update -qq >/dev/null 2>&1 || true
    DEBIAN_FRONTEND=noninteractive apt-get -o Acquire::http::Timeout=8 -o Acquire::https::Timeout=8 install -y -qq curl ca-certificates >/dev/null 2>&1 || true
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q curl ca-certificates >/dev/null 2>&1 || true
  elif command -v yum >/dev/null 2>&1; then
    yum install -y -q curl ca-certificates >/dev/null 2>&1 || true
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache curl ca-certificates >/dev/null 2>&1 || true
  fi
fi

tmp_bin="/etc/portlimit/.portlimit-install.$$"
tmp_err="${tmp_bin}.err"
tmp_sh="/etc/portlimit/.portlimit-script.$$"
trap 'rm -f "$tmp_bin" "$tmp_err" "$tmp_sh" 2>/dev/null || true' EXIT
diag_log=""

is_valid_elf() {
  f="$1"
  [ -s "$f" ] || return 1
  sz=$(wc -c < "$f" 2>/dev/null || echo 0)
  [ "$sz" -gt 1048576 ] || return 1
  if command -v od >/dev/null 2>&1; then
    magic=$(dd if="$f" bs=1 count=4 2>/dev/null | od -An -tx1 2>/dev/null | tr -d ' \n' || true)
    [ "$magic" = "7f454c46" ] || return 1
  fi
  return 0
}

try_dl_bin() {
  u="$1"
  mode="$2"
  rm -f "$tmp_bin" "$tmp_err" 2>/dev/null || true
  if command -v curl >/dev/null 2>&1; then
    if [ "$mode" = "ipv4" ]; then
      curl -4 -fsSL --retry 2 --retry-delay 1 --connect-timeout 6 --max-time 60 -H 'Cache-Control: no-cache' "$u" -o "$tmp_bin" 2>"$tmp_err" || true
    else
      curl -fsSL --retry 2 --retry-delay 1 --connect-timeout 6 --max-time 60 -H 'Cache-Control: no-cache' "$u" -o "$tmp_bin" 2>"$tmp_err" || true
    fi
  elif command -v wget >/dev/null 2>&1; then
    if [ "$mode" = "ipv4" ]; then
      wget -4 --no-cache -q --timeout=45 -O "$tmp_bin" "$u" 2>"$tmp_err" || true
    else
      wget --no-cache -q --timeout=45 -O "$tmp_bin" "$u" 2>"$tmp_err" || true
    fi
  else
    diag_log="${diag_log}[missing curl/wget] "
    return 1
  fi
  if is_valid_elf "$tmp_bin"; then
    return 0
  fi
  err_msg=$(tr '\n' ' ' < "$tmp_err" 2>/dev/null | cut -c1-140 || true)
  rm -f "$tmp_bin" "$tmp_err" 2>/dev/null || true
  diag_log="${diag_log}[${mode} ${u}: ${err_msg:-invalid_binary}] "
  return 1
}

bin_base="%s/portlimit-linux-${goarch}"
downloaded=0
for u in \
  "$bin_base" \
  "https://gh-proxy.com/${bin_base}" \
  "https://ghproxy.net/${bin_base}"
do
  if try_dl_bin "$u" "auto" || try_dl_bin "$u" "ipv4"; then
    downloaded=1
    echo "PORTLIMIT_PULL_SOURCE=$u"
    break
  fi
done

if [ "$downloaded" -eq 1 ]; then
  chmod 0755 "$tmp_bin"
  "$tmp_bin" install
  echo "PORTLIMIT_INSTALL_OK=1"
  exit 0
fi

# 备用回退：落地保存 install.sh 脚本文件并校验非空后再执行（绝不走无 pipefail 管道）
TS=$(date +%%s 2>/dev/null || echo 0)
for sh_u in \
  "%s?ts=${TS}" \
  "https://gh-proxy.com/%s?ts=${TS}"
do
  rm -f "$tmp_sh" "$tmp_err" 2>/dev/null || true
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 2 --retry-delay 1 --connect-timeout 6 --max-time 30 -H 'Cache-Control: no-cache' "$sh_u" -o "$tmp_sh" 2>"$tmp_err" || curl -4 -fsSL --connect-timeout 6 --max-time 30 -H 'Cache-Control: no-cache' "$sh_u" -o "$tmp_sh" 2>"$tmp_err" || true
  elif command -v wget >/dev/null 2>&1; then
    wget --no-cache -q --timeout=25 -O "$tmp_sh" "$sh_u" 2>"$tmp_err" || wget -4 --no-cache -q --timeout=25 -O "$tmp_sh" "$sh_u" 2>"$tmp_err" || true
  fi
  if [ -s "$tmp_sh" ] && head -n 1 "$tmp_sh" 2>/dev/null | grep -q '^#!'; then
    if bash "$tmp_sh"; then
      echo "PORTLIMIT_INSTALL_OK=1"
      exit 0
    fi
  fi
  err_msg=$(tr '\n' ' ' < "$tmp_err" 2>/dev/null | cut -c1-140 || true)
  diag_log="${diag_log}[script ${sh_u}: ${err_msg:-failed}] "
done

echo "远端下载 PortLimit 失败: ${diag_log}" >&2
exit 1`, portLimitPreInstallSetupShell(), portLimitReleaseDownloadBase, portLimitInstallURL, portLimitInstallURL)
}

var portLimitLocalFetchURLsOverride func(goarch string) []string

func fetchPortLimitBinaryToLocalCache(goarch string) ([]byte, string, error) {
	cacheDir := filepath.Join(os.TempDir(), "santianshell-portlimit-cache")
	cacheFile := filepath.Join(cacheDir, fmt.Sprintf("portlimit-%s-linux-%s", portLimitRecommendedVersion, goarch))
	if cached, err := os.ReadFile(cacheFile); err == nil && len(cached) > (1<<20) && bytes.HasPrefix(cached, []byte{0x7f, 'E', 'L', 'F'}) {
		return cached, "local-cache:" + filepath.Base(cacheFile), nil
	}

	urls := portLimitBinaryDownloadURLs(goarch)
	if portLimitLocalFetchURLsOverride != nil {
		urls = portLimitLocalFetchURLsOverride(goarch)
	}

	transports := []*http.Transport{
		{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 15 * time.Second},
		{Proxy: nil, ResponseHeaderTimeout: 15 * time.Second},
	}

	var errs []string
	for _, tr := range transports {
		httpClient := &http.Client{Transport: tr, Timeout: 90 * time.Second}
		for _, u := range urls {
			req, reqErr := http.NewRequest(http.MethodGet, u, nil)
			if reqErr != nil {
				continue
			}
			req.Header.Set("Cache-Control", "no-cache")
			req.Header.Set("User-Agent", "SanTianShell-PortLimitFetcher/1.0")
			resp, doErr := httpClient.Do(req)
			if doErr != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", u, doErr))
				continue
			}
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 40<<20))
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || readErr != nil {
				errs = append(errs, fmt.Sprintf("%s: HTTP %d (%v)", u, resp.StatusCode, readErr))
				continue
			}
			if len(body) <= (1<<20) || !bytes.HasPrefix(body, []byte{0x7f, 'E', 'L', 'F'}) {
				errs = append(errs, fmt.Sprintf("%s: 返回内容不是有效的 Linux ELF 二进制 (%d bytes)", u, len(body)))
				continue
			}
			_ = os.MkdirAll(cacheDir, 0o755)
			_ = os.WriteFile(cacheFile, body, 0o644)
			return body, u, nil
		}
	}
	if len(errs) > 4 {
		errs = errs[:4]
	}
	return nil, "", fmt.Errorf("本机拉取 PortLimit 安装包兜底也失败: %s", strings.Join(errs, "; "))
}

func parseRemotePortLimitArchFromOutput(output string) string {
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "REMOTE_ARCH=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "REMOTE_ARCH="))
		}
	}
	return ""
}

func (s *Service) relayPortLimitInstallViaSSH(alias string, knownUnameArch string) CommandResult {
	vps, err := s.getVPS(alias)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	client, release, err := s.acquireInteractiveSSH(vps, 90)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}
	defer release()

	rawArch := strings.TrimSpace(knownUnameArch)
	if rawArch == "" {
		archRes := executeSSH(client, "uname -m 2>/dev/null || echo unknown", 15)
		rawArch = strings.TrimSpace(archRes.Stdout)
	}
	goarch, err := normalizePortLimitArch(rawArch)
	if err != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: err.Error()}
	}

	binBytes, srcDesc, fetchErr := fetchPortLimitBinaryToLocalCache(goarch)
	if fetchErr != nil {
		return CommandResult{Success: false, ExitCode: -1, Message: fetchErr.Error()}
	}
	sum := sha256.Sum256(binBytes)
	wantSHA := hex.EncodeToString(sum[:])

	mkRes := executeSSH(client, `set -e
stage_dir="/var/tmp"
if [ ! -d "$stage_dir" ] || [ ! -w "$stage_dir" ]; then
  stage_dir="/tmp"
fi
f=$(mktemp "${stage_dir}/santianshell-portlimit.XXXXXX")
chmod 600 "$f" 2>/dev/null || true
echo "PL_STAGE=$f"`, 15)
	stagePath := ""
	for _, line := range strings.Split(strings.ReplaceAll(mkRes.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "PL_STAGE=") {
			stagePath = strings.TrimSpace(strings.TrimPrefix(line, "PL_STAGE="))
		}
	}
	if !mkRes.Success || stagePath == "" {
		return CommandResult{Success: false, ExitCode: -1, Message: "远端无法创建临时接收文件"}
	}
	cleanupStage := func() {
		_ = executeSSH(client, "rm -f "+shellQuote(stagePath)+" 2>/dev/null || true", 10)
	}

	recvCmd := fmt.Sprintf(`set -e
dst=%s
want_sha=%s
cat > "$dst"
[ -s "$dst" ]
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$dst" 2>/dev/null | awk '{print $1}' || true)
  if [ "$got" != "$want_sha" ]; then
    rm -f "$dst" 2>/dev/null || true
    echo "PortLimit SSH 传输 SHA256 不一致: 期望 $want_sha，实际 $got" >&2
    exit 1
  fi
fi
echo "PL_RELAY_RECV_OK=1"`, shellQuote(stagePath), shellQuote(wantSHA))
	recvRes := executeSSHWithInput(client, recvCmd, binBytes, 120)
	if !recvRes.Success || !strings.Contains(recvRes.Stdout, "PL_RELAY_RECV_OK=1") {
		cleanupStage()
		recvRes.Success = false
		return recvRes
	}

	installCmd := fmt.Sprintf(`set -e
%s
src=%s
run_bin="/etc/portlimit/.portlimit-relay-install.$$"
trap 'rm -f "$src" "$run_bin" 2>/dev/null || true' EXIT
cp -f "$src" "$run_bin"
rm -f "$src" 2>/dev/null || true
chmod 0755 "$run_bin"
"$run_bin" install
echo "PORTLIMIT_RELAY_SOURCE=%s"
echo "PORTLIMIT_INSTALL_OK=1"`, portLimitPreInstallSetupShell(), shellQuote(stagePath), strings.ReplaceAll(srcDesc, `"`, ""))
	posixCmd := "sh -c '" + strings.ReplaceAll(installCmd, "'", `'\''`) + "'"
	instRes := executeSSH(client, s.wrapRootCommand(vps, posixCmd), 90)
	if !instRes.Success {
		cleanupStage()
	}
	return instRes
}

func (s *Service) deployPortLimit(alias string, isUpgrade bool) PortLimitState {
	res := s.runPortLimitSSHCommand(alias, buildPortLimitDeployCommand(), 120)
	output := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(res.Stdout), strings.TrimSpace(res.Stderr)}, "\n"))
	if !res.Success || !strings.Contains(res.Stdout, "PORTLIMIT_INSTALL_OK=1") {
		knownArch := parseRemotePortLimitArchFromOutput(output)
		relayRes := s.relayPortLimitInstallViaSSH(alias, knownArch)
		relayOut := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(relayRes.Stdout), strings.TrimSpace(relayRes.Stderr)}, "\n"))
		if output != "" && relayOut != "" {
			output = output + "\n[自动切换本机拉取并经 SSH 下发安装]\n" + relayOut
		} else if relayOut != "" {
			output = relayOut
		}
		if !relayRes.Success || !strings.Contains(relayRes.Stdout, "PORTLIMIT_INSTALL_OK=1") {
			failMsg := "安装 PortLimit 失败"
			if isUpgrade {
				failMsg = "升级 PortLimit 失败"
			}
			return PortLimitState{
				Success: false,
				Alias:   alias,
				State:   "error",
				Message: firstNonEmpty(relayRes.Message, res.Message, failMsg),
				Output:  output,
			}
		}
	}

	// Wait briefly for daemon socket to come online after systemd starts/restarts it.
	var state PortLimitState
	for attempt := 0; attempt < 8; attempt++ {
		state = s.GetPortLimitState(alias)
		if state.State == "running" && state.Status != nil {
			state.Output = output
			if isUpgrade {
				ver := strings.TrimSpace(state.Status.Version)
				if ver != "" {
					state.Message = fmt.Sprintf("PortLimit 已无损升级至 v%s（原有限速规则与白名单已完整保留）", ver)
				} else {
					state.Message = "PortLimit 已无损升级至最新版本（原有限速规则与白名单已完整保留）"
				}
			} else {
				state.Message = "PortLimit 安装成功（当前默认不限速，设置限速值后立即生效）"
			}
			return state
		}
		time.Sleep(600 * time.Millisecond)
	}
	state.Success = false
	state.Output = output
	if state.State == "" || state.State == "not_installed" {
		state.State = "error"
	}
	if isUpgrade {
		state.Message = "升级命令已执行，但后台服务尚未就绪，请查看下方日志"
	} else {
		state.Message = "安装命令已执行，但未检测到运行中的 PortLimit 服务，请查看下方日志"
	}
	return state
}

func (s *Service) InstallPortLimit(alias string) PortLimitState {
	return s.deployPortLimit(alias, false)
}

func (s *Service) UpgradePortLimit(alias string) PortLimitState {
	return s.deployPortLimit(alias, true)
}

func (s *Service) StartPortLimitService(alias string) PortLimitState {
	cmd := "systemctl enable --now portlimit.service || systemctl restart portlimit.service"
	res := s.runPortLimitSSHCommand(alias, cmd, 30)
	output := strings.TrimSpace(strings.Join([]string{strings.TrimSpace(res.Stdout), strings.TrimSpace(res.Stderr)}, "\n"))
	if !res.Success {
		return PortLimitState{
			Success: false,
			Alias:   alias,
			State:   "error",
			Message: firstNonEmpty(res.Message, "启动 portlimit.service 失败"),
			Output:  output,
		}
	}
	for attempt := 0; attempt < 5; attempt++ {
		state := s.GetPortLimitState(alias)
		if state.State == "running" && state.Status != nil {
			state.Output = output
			state.Message = "PortLimit 服务已启动"
			return state
		}
		time.Sleep(500 * time.Millisecond)
	}
	state := s.GetPortLimitState(alias)
	state.Output = output
	return state
}

func (s *Service) UninstallPortLimit(alias string) CommandResult {
	uninstallCmd := fmt.Sprintf(`set -e
if [ -x %s ]; then
  %s uninstall -y
else
  systemctl disable --now portlimit.service 2>/dev/null || true
  rm -f /etc/systemd/system/portlimit.service
  systemctl daemon-reload 2>/dev/null || true
  rm -rf /run/portlimit /etc/portlimit /usr/local/bin/portlimit
  if [ -L /usr/local/bin/pt ] && [ "$(readlink /usr/local/bin/pt)" = "/usr/local/bin/portlimit" ]; then
    rm -f /usr/local/bin/pt
  fi
  if command -v tc >/dev/null 2>&1; then
    for dev in /sys/class/net/*; do
      name="$(basename "$dev")"
      tc filter del dev "$name" egress pref 49152 2>/dev/null || true
      tc filter del dev "$name" ingress pref 49152 2>/dev/null || true
    done
  fi
  if command -v nft >/dev/null 2>&1; then
    nft delete table inet portlimit_fb 2>/dev/null || true
  fi
  echo "✓ PortLimit 已彻底清理。"
fi`, portLimitBinaryPath, portLimitBinaryPath)
	res := s.runPortLimitSSHCommand(alias, uninstallCmd, 45)
	if res.Success && strings.TrimSpace(res.Message) == "" {
		res.Message = "PortLimit 已彻底卸载，限速规则与开机自启已清理"
	}
	return res
}

func (s *Service) ExecutePortLimitAction(alias string, req PortLimitActionRequest) PortLimitActionResponse {
	if strings.EqualFold(strings.TrimSpace(req.Action), "apply_global") {
		return s.executePortLimitApplyGlobal(alias, req)
	}
	wire, err := buildPortLimitWireRequest(req)
	if err != nil {
		return PortLimitActionResponse{OK: false, Error: err.Error()}
	}
	rawJSON, err := json.Marshal(wire)
	if err != nil {
		return PortLimitActionResponse{OK: false, Error: fmt.Sprintf("序列化请求失败: %v", err)}
	}
	res := s.runPortLimitSSHCommand(alias, buildPortLimitIPCCommand(rawJSON), 25)
	stdout := strings.TrimSpace(res.Stdout)
	if !res.Success && stdout == "" {
		return PortLimitActionResponse{
			OK:    false,
			Error: firstNonEmpty(res.Message, res.Stderr, "执行 PortLimit 操作失败"),
		}
	}
	// Extract the last JSON line from stdout in case sudo or shell printed a banner line.
	jsonLine := extractLastJSONLine(stdout)
	if jsonLine == "" {
		return PortLimitActionResponse{
			OK:    false,
			Error: firstNonEmpty(res.Stderr, res.Message, "PortLimit 未返回有效 JSON 响应"),
		}
	}
	var resp PortLimitActionResponse
	if err := json.Unmarshal([]byte(jsonLine), &resp); err != nil {
		return PortLimitActionResponse{
			OK:    false,
			Error: fmt.Sprintf("解析 PortLimit 响应失败: %v", err),
		}
	}
	// For mutating actions, refresh status immediately so UI updates atomically.
	if resp.OK && wire.Action != "status" && wire.Action != "diagnostics" {
		if refreshed := s.GetPortLimitState(alias); refreshed.State == "running" && refreshed.Status != nil {
			resp.Status = refreshed.Status
		}
	}
	return resp
}

func (s *Service) executePortLimitApplyGlobal(alias string, req PortLimitActionRequest) PortLimitActionResponse {
	unit := strings.TrimSpace(req.Unit)
	if unit == "" {
		unit = strings.TrimSpace(req.DefaultUnit)
	}
	if unit != "MB/s" {
		unit = "Mbps"
	}
	req.DefaultUnit = unit
	req.Unit = unit
	wire, err := buildPortLimitWireRequest(req)
	if err != nil {
		return PortLimitActionResponse{OK: false, Error: err.Error()}
	}
	steps := []portLimitIPCWireRequest{
		{Action: "set_unit", Unit: unit},
		{Action: "set_port_bounds", PortStart: wire.PortStart, PortEnd: wire.PortEnd},
		{Action: "set_default", RateBps: wire.RateBps},
	}
	if wire.RateBps > 0 {
		steps = append(steps, portLimitIPCWireRequest{Action: "resume"})
	}
	var cmds []string
	for _, step := range steps {
		raw, err := json.Marshal(step)
		if err != nil {
			return PortLimitActionResponse{OK: false, Error: err.Error()}
		}
		cmds = append(cmds, buildPortLimitIPCCommand(raw))
	}
	res := s.runPortLimitSSHCommand(alias, strings.Join(cmds, "\n"), 30)
	if !res.Success && strings.TrimSpace(res.Stdout) == "" {
		return PortLimitActionResponse{
			OK:    false,
			Error: firstNonEmpty(res.Message, res.Stderr, "应用全局限速失败"),
		}
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
			continue
		}
		var stepResp PortLimitActionResponse
		if json.Unmarshal([]byte(trimmed), &stepResp) == nil && !stepResp.OK {
			return stepResp
		}
	}
	refreshed := s.GetPortLimitState(alias)
	msg := fmt.Sprintf("已取消默认限速（端口范围 %d-%d 当前不限速）", wire.PortStart, wire.PortEnd)
	if wire.RateBps > 0 {
		if unit == "MB/s" {
			msg = fmt.Sprintf("已开启限速：%d-%d 端口每端口限速 %.2f MB/s", wire.PortStart, wire.PortEnd, float64(wire.RateBps)/1_000_000)
		} else {
			msg = fmt.Sprintf("已开启限速：%d-%d 端口每端口限速 %.1f Mbps", wire.PortStart, wire.PortEnd, float64(wire.RateBps)/125_000)
		}
	}
	return PortLimitActionResponse{
		OK:      true,
		Message: msg,
		Status:  refreshed.Status,
	}
}

func extractLastJSONLine(output string) string {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") && strings.HasSuffix(line, "}") {
			return line
		}
	}
	return ""
}
