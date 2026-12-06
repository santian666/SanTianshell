package remote

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultSSHClientVersion = "SSH-2.0-OpenSSH_9.6"
	defaultLocalProxyPort   = 20808
	maxHTTPProxyHeaderBytes = 16 << 10
)

type ProxyEndpoint struct {
	Host              string `json:"host"`
	Port              int    `json:"port"`
	Scheme            string `json:"scheme"`
	Username          string `json:"username,omitempty"`
	Password          string `json:"-"`
	AllowHTTPFallback bool   `json:"-"`
}

type SystemProxyInfo struct {
	Enabled   bool            `json:"enabled"`
	Host      string          `json:"host"`
	Port      int             `json:"port"`
	Scheme    string          `json:"scheme"`
	Raw       string          `json:"raw"`
	Endpoints []ProxyEndpoint `json:"-"`
}

var (
	systemProxyProvider = readPlatformSystemProxy
	directTCPDialFunc   = dialDirectTCPContext

	localProxyBypassMu    sync.Mutex
	localProxyBypassCache = make(map[string]time.Time)
)

const localProxyBypassTTL = 2 * time.Minute

func canFallbackLocalProxyToDirect(h Host, target string) bool {
	if !h.ProxyEnabled || h.JumpDial != nil {
		return false
	}
	if !isLoopbackProxyHost(h.ProxyHost) {
		return false
	}
	if strings.TrimSpace(h.ProxyUsername) != "" || h.ProxyPassword != "" {
		return false
	}
	host := strings.TrimSpace(target)
	if splitHost, _, err := net.SplitHostPort(target); err == nil {
		host = strings.TrimSpace(splitHost)
	}
	if host == "" || isLoopbackProxyHost(host) {
		return false
	}
	// RFC 5737 TEST-NET 文档保留地址仅用于离线单元测试模拟，不触发真实网卡直连回退
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			if (ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 2) ||
				(ip4[0] == 198 && ip4[1] == 51 && ip4[2] == 100) ||
				(ip4[0] == 203 && ip4[1] == 0 && ip4[2] == 113) {
				return false
			}
		}
	}
	return true
}

func localProxyBypassCacheKey(h Host, target string) string {
	return fmt.Sprintf("%s|%s:%d|%s",
		strings.ToLower(strings.TrimSpace(target)),
		strings.ToLower(strings.TrimSpace(h.ProxyHost)),
		h.ProxyPort,
		effectiveSystemProxyKey(h),
	)
}

func isCachedLocalProxyBypass(h Host, target string) bool {
	key := localProxyBypassCacheKey(h, target)
	localProxyBypassMu.Lock()
	defer localProxyBypassMu.Unlock()
	exp, ok := localProxyBypassCache[key]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(localProxyBypassCache, key)
		return false
	}
	return true
}

func markLocalProxyBypass(h Host, target string) {
	key := localProxyBypassCacheKey(h, target)
	localProxyBypassMu.Lock()
	localProxyBypassCache[key] = time.Now().Add(localProxyBypassTTL)
	localProxyBypassMu.Unlock()
}

func clearLocalProxyBypass(h Host, target string) {
	key := localProxyBypassCacheKey(h, target)
	localProxyBypassMu.Lock()
	delete(localProxyBypassCache, key)
	localProxyBypassMu.Unlock()
}

func isPreBannerProxyDropError(err error, stage ConnectionStage, received string) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if stage != StageDNS && stage != StageTCP && stage != StageSOCKS5 && stage != StageSSHHandshake {
		return false
	}
	if strings.TrimSpace(received) != "" {
		return false
	}
	return true
}

func ReadSystemProxy() SystemProxyInfo {
	return systemProxyProvider()
}

func isLoopbackProxyHost(host string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(host))
	return trimmed == "" || trimmed == "127.0.0.1" || trimmed == "localhost" || trimmed == "::1"
}

func effectiveSystemProxyKey(h Host) string {
	if !h.ProxyEnabled || !isLoopbackProxyHost(h.ProxyHost) {
		return ""
	}
	if strings.TrimSpace(h.ProxyUsername) != "" || h.ProxyPassword != "" {
		return ""
	}
	sys := systemProxyProvider()
	if !sys.Enabled || sys.Host == "" || sys.Port <= 0 {
		return ""
	}
	return fmt.Sprintf("%s://%s:%d", sys.Scheme, sys.Host, sys.Port)
}

type rankedProxyEndpoint struct {
	priority int
	index    int
	endpoint ProxyEndpoint
}

func ParseSystemProxyValue(raw string) SystemProxyInfo {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return SystemProxyInfo{}
	}
	var ranked []rankedProxyEndpoint
	parts := strings.Split(trimmed, ";")
	for idx, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		priority, scheme, addrText, ok := classifySystemProxyEntry(part)
		if !ok {
			continue
		}
		ep, err := parseProxyAddressEndpoint(addrText, scheme)
		if err != nil || ep.Host == "" || ep.Port < 1 || ep.Port > 65535 {
			continue
		}
		ranked = append(ranked, rankedProxyEndpoint{
			priority: priority,
			index:    idx,
			endpoint: ep,
		})
	}
	if len(ranked) == 0 {
		return SystemProxyInfo{Raw: trimmed}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].priority != ranked[j].priority {
			return ranked[i].priority > ranked[j].priority
		}
		return ranked[i].index < ranked[j].index
	})
	seen := make(map[string]struct{}, len(ranked))
	endpoints := make([]ProxyEndpoint, 0, len(ranked))
	for _, item := range ranked {
		key := strings.ToLower(fmt.Sprintf("%s:%d", item.endpoint.Host, item.endpoint.Port))
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		endpoints = append(endpoints, item.endpoint)
	}
	top := endpoints[0]
	schemeLabel := top.Scheme
	if schemeLabel == "" || schemeLabel == "auto" {
		schemeLabel = "mixed"
	}
	return SystemProxyInfo{
		Enabled:   true,
		Host:      top.Host,
		Port:      top.Port,
		Scheme:    schemeLabel,
		Raw:       trimmed,
		Endpoints: endpoints,
	}
}

func classifySystemProxyEntry(part string) (int, string, string, bool) {
	if strings.Contains(part, "=") && !strings.Contains(part, "://") {
		pair := strings.SplitN(part, "=", 2)
		scheme := strings.ToLower(strings.TrimSpace(pair[0]))
		value := strings.TrimSpace(pair[1])
		switch scheme {
		case "socks5", "socks5h":
			return 4, "socks5", value, true
		case "socks":
			return 3, "socks", value, true
		case "http", "https":
			return 1, "http", value, true
		default:
			return 0, "", "", false
		}
	}
	lower := strings.ToLower(part)
	if idx := strings.Index(lower, "://"); idx >= 0 {
		switch lower[:idx] {
		case "socks5", "socks5h":
			return 4, "socks5", part, true
		case "socks":
			return 3, "socks", part, true
		case "http", "https":
			return 1, "http", part, true
		default:
			return 0, "", "", false
		}
	}
	return 2, "auto", part, true
}

func parseProxyAddressEndpoint(raw string, scheme string) (ProxyEndpoint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ProxyEndpoint{}, errors.New("空代理地址")
	}
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil {
			return ProxyEndpoint{}, err
		}
		host := strings.TrimSpace(parsed.Hostname())
		port, err := strconv.Atoi(strings.TrimSpace(parsed.Port()))
		if err != nil || host == "" || port < 1 || port > 65535 {
			return ProxyEndpoint{}, errors.New("代理 URL 无效")
		}
		ep := ProxyEndpoint{
			Host:              host,
			Port:              port,
			Scheme:            scheme,
			AllowHTTPFallback: scheme == "auto" || scheme == "socks",
		}
		if parsed.User != nil {
			ep.Username = parsed.User.Username()
			ep.Password, _ = parsed.User.Password()
		}
		return ep, nil
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return ProxyEndpoint{}, err
	}
	host = strings.TrimSpace(host)
	port, err := strconv.Atoi(strings.TrimSpace(portText))
	if err != nil || host == "" || port < 1 || port > 65535 {
		return ProxyEndpoint{}, errors.New("代理端口无效")
	}
	return ProxyEndpoint{
		Host:              host,
		Port:              port,
		Scheme:            scheme,
		AllowHTTPFallback: scheme == "auto" || scheme == "socks",
	}, nil
}

type proxyCandidatePlan struct {
	endpoint        ProxyEndpoint
	onlyIfDialFails bool
}

func buildProxyCandidatePlan(h Host) ([]proxyCandidatePlan, error) {
	proxyHost := strings.TrimSpace(h.ProxyHost)
	if proxyHost == "" {
		proxyHost = "127.0.0.1"
	}
	proxyPort := h.ProxyPort
	if proxyPort == 0 {
		proxyPort = defaultLocalProxyPort
	}
	if proxyPort < 1 || proxyPort > 65535 {
		return nil, errors.New("SOCKS5 代理端口必须在 1-65535 之间")
	}

	loopback := isLoopbackProxyHost(proxyHost)
	hasAuth := strings.TrimSpace(h.ProxyUsername) != "" || h.ProxyPassword != ""
	configured := ProxyEndpoint{
		Host:              proxyHost,
		Port:              proxyPort,
		Scheme:            "socks5",
		Username:          h.ProxyUsername,
		Password:          h.ProxyPassword,
		AllowHTTPFallback: loopback && !hasAuth,
	}

	if !loopback || hasAuth {
		return []proxyCandidatePlan{{endpoint: configured}}, nil
	}

	sys := systemProxyProvider()
	if !sys.Enabled || len(sys.Endpoints) == 0 {
		return []proxyCandidatePlan{{endpoint: configured}}, nil
	}

	var plans []proxyCandidatePlan
	seen := make(map[string]struct{}, len(sys.Endpoints)+1)
	addPlan := func(ep ProxyEndpoint, onlyIfDialFails bool) {
		key := strings.ToLower(fmt.Sprintf("%s:%d", ep.Host, ep.Port))
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		plans = append(plans, proxyCandidatePlan{endpoint: ep, onlyIfDialFails: onlyIfDialFails})
	}

	// 当主机仍处于默认占位端口 (0 / 20808) 且系统已启用 Windows 系统代理时，优先直接走当前系统代理端口。
	if h.ProxyPort == 0 || h.ProxyPort == defaultLocalProxyPort {
		for _, ep := range sys.Endpoints {
			addPlan(ep, false)
		}
		addPlan(configured, true)
		return plans, nil
	}

	// 若用户填过其他本机端口（如旧代理软件端口），优先尝试用户配置端口；当该本机端口未监听时自动回退当前系统代理。
	addPlan(configured, false)
	for _, ep := range sys.Endpoints {
		addPlan(ep, true)
	}
	return plans, nil
}

type prefixedConn struct {
	net.Conn
	prefix []byte
}

func (c *prefixedConn) Read(p []byte) (int, error) {
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

func negotiateHTTPConnect(ctx context.Context, conn net.Conn, ep ProxyEndpoint, target string, timeout time.Duration) (net.Conn, error) {
	stopCancelWatch := closeConnectionOnCancel(ctx, conn)
	defer stopCancelWatch()
	fail := func(err error) (net.Conn, error) {
		_ = conn.Close()
		return nil, wrapConnectionError(StageSOCKS5, errorWithContext(ctx, err))
	}
	_ = conn.SetDeadline(connectionDeadline(ctx, timeout))

	var req strings.Builder
	fmt.Fprintf(&req, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: keep-alive\r\n", target, target)
	if strings.TrimSpace(ep.Username) != "" || ep.Password != "" {
		cred := base64.StdEncoding.EncodeToString([]byte(ep.Username + ":" + ep.Password))
		fmt.Fprintf(&req, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	req.WriteString("\r\n")

	if _, err := io.WriteString(conn, req.String()); err != nil {
		return fail(fmt.Errorf("发送 HTTP 代理 CONNECT 请求失败: %w", err))
	}

	br := bufio.NewReaderSize(conn, 4096)
	statusLine, err := readBoundedLine(br, maxHTTPProxyHeaderBytes)
	if err != nil {
		return fail(fmt.Errorf("读取 HTTP 代理响应失败: %w", err))
	}
	fields := strings.Fields(statusLine)
	if len(fields) < 2 || !strings.HasPrefix(strings.ToUpper(fields[0]), "HTTP/") {
		return fail(errors.New("代理响应协议无效"))
	}
	statusCode, convErr := strconv.Atoi(fields[1])
	if convErr != nil {
		return fail(errors.New("HTTP 代理状态码无效"))
	}

	readBytes := len(statusLine)
	for {
		line, hdrErr := readBoundedLine(br, maxHTTPProxyHeaderBytes-readBytes)
		if hdrErr != nil {
			return fail(fmt.Errorf("读取 HTTP 代理响应头失败: %w", hdrErr))
		}
		readBytes += len(line)
		if line == "\r\n" || line == "\n" {
			break
		}
	}

	if statusCode != 200 {
		return fail(fmt.Errorf("代理 CONNECT 连接目标失败：%s", strings.TrimSpace(statusLine)))
	}
	if err = ctx.Err(); err != nil {
		return fail(err)
	}
	_ = conn.SetDeadline(time.Time{})

	if buffered := br.Buffered(); buffered > 0 {
		extra := make([]byte, buffered)
		if _, err := io.ReadFull(br, extra); err != nil {
			return fail(err)
		}
		return &prefixedConn{Conn: conn, prefix: extra}, nil
	}
	return conn, nil
}

func readBoundedLine(br *bufio.Reader, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		return "", errors.New("HTTP 代理响应头过大")
	}
	var line strings.Builder
	for line.Len() < maxBytes {
		b, err := br.ReadByte()
		if err != nil {
			return line.String(), err
		}
		line.WriteByte(b)
		if b == '\n' {
			return line.String(), nil
		}
	}
	return "", errors.New("HTTP 代理响应头超过限制")
}

func drainSSHBannerLine(conn net.Conn) error {
	var buf [64]byte
	total := 0
	gotAny := false
	for total < 256 {
		n, err := conn.Read(buf[:])
		if n > 0 {
			gotAny = true
			total += n
			for i := 0; i < n; i++ {
				if buf[i] == '\n' {
					return nil
				}
			}
		}
		if err != nil {
			if gotAny && errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
	return nil
}
