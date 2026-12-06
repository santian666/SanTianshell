package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

type tunRouteSnapshot struct {
	checkedAt       time.Time
	hasProxyTUN     bool
	physicalIfIndex int
	physicalLocalIP net.IP
	tunIfIndexes    map[int]string
}

var (
	tunRouteCacheMu sync.Mutex
	tunRouteCache   tunRouteSnapshot
	tunDetectorFunc = detectPlatformTUNState
)

const tunRouteCacheTTL = 3 * time.Second

func currentTUNState() (hasTUN bool, physicalIfIndex int, physicalLocalIP net.IP, tunIfs map[int]string) {
	tunRouteCacheMu.Lock()
	defer tunRouteCacheMu.Unlock()
	if !tunRouteCache.checkedAt.IsZero() && time.Since(tunRouteCache.checkedAt) < tunRouteCacheTTL {
		return tunRouteCache.hasProxyTUN, tunRouteCache.physicalIfIndex, tunRouteCache.physicalLocalIP, tunRouteCache.tunIfIndexes
	}
	has, physIdx, physIP, ifs := tunDetectorFunc()
	tunRouteCache = tunRouteSnapshot{
		checkedAt:       time.Now(),
		hasProxyTUN:     has,
		physicalIfIndex: physIdx,
		physicalLocalIP: physIP,
		tunIfIndexes:    ifs,
	}
	return has, physIdx, physIP, ifs
}

// HasActiveProxyTUN 检测本机是否存在活跃的代理 TUN 虚拟网卡（如 SanTian / Clash / Mihomo / Sing-box TUN）。
func HasActiveProxyTUN() bool {
	has, _, _, _ := currentTUNState()
	return has
}

// IsFakeIP 判断 IP 是否属于 RFC 2544 / 代理工具常用的 Fake-IP 保留段 (198.18.0.0/15)。
func IsFakeIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	return ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19)
}

// IsProxyTUNCarrierIP 判断本地套接字源地址是否落在常见代理 TUN 虚拟网段（198.18.0.0/15 或 172.19.0.0/16）。
func IsProxyTUNCarrierIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if IsFakeIP(ip4) {
		return true
	}
	return ip4[0] == 172 && ip4[1] == 19
}

func isPublicRoutableIPv4(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if ip4.IsLoopback() || ip4.IsPrivate() || ip4.IsLinkLocalUnicast() || ip4.IsMulticast() || ip4.IsUnspecified() {
		return false
	}
	if IsFakeIP(ip4) {
		return false
	}
	// CGNAT 100.64.0.0/10（常用于 Tailscale / 运营商内网）不强制绕过，避免影响组网访问。
	if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return false
	}
	return true
}

func isTrustedMeshOrCorporateVPN(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, vpnKeyword := range []string{"tailscale", "zerotier", "wireguard", "openvpn", "radmin", "hamachi", "anyconnect", "fortinet", "globalprotect"} {
		if strings.Contains(lower, vpnKeyword) {
			return true
		}
	}
	return false
}

func isLikelyProxyTUNInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" || isTrustedMeshOrCorporateVPN(lower) {
		return false
	}
	for _, kw := range []string{
		"santian", "mihomo", "clash", "sing-box", "singbox", "sing-tun",
		"nekoray", "nekobox", "flclash", "v2ray", "xray", "wintun", "tun2socks", "meta",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return lower == "tun" || lower == "tun0" || strings.HasPrefix(lower, "utun")
}

func isVirtualNonPhysicalInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, kw := range []string{"vmware", "vbox", "virtualbox", "vethernet", "hyper-v", "wsl", "docker", "loopback", "npcap", "bluetooth", "tap-windows"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func newPhysicalBypassDialer(timeout time.Duration, physIfIndex int, physLocalIP net.IP) net.Dialer {
	d := net.Dialer{Timeout: timeout}
	if ip4 := physLocalIP.To4(); ip4 != nil {
		d.LocalAddr = &net.TCPAddr{IP: ip4}
	}
	if physIfIndex > 0 {
		d.Control = bindIPv4InterfaceControl(physIfIndex)
	}
	return d
}

// ProxyPortBlockedError 表示代理出口或 TUN+WFP 内核防泄露确定性拦截了目标端口，避免无意义重复重连。
type ProxyPortBlockedError struct {
	Message string
	Err     error
}

func (e *ProxyPortBlockedError) Error() string {
	return e.Message
}

func (e *ProxyPortBlockedError) Unwrap() error {
	return e.Err
}

type tunFallbackConn struct {
	net.Conn
	bypassPermissionBlocked bool
}

func isBypassPermissionBlockedConn(conn net.Conn) bool {
	if tfc, ok := conn.(*tunFallbackConn); ok {
		return tfc.bypassPermissionBlocked
	}
	return false
}

// ResolveRealHostIP 解析主机真实公网 IP；当检测到 TUN Fake-IP (198.18.0.0/15) 或需防污染时通过物理网卡 TCP DNS 查询。
func ResolveRealHostIP(ctx context.Context, host string, preferCleanDNS bool) (net.IP, error) {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return nil, errors.New("主机地址为空")
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		return ip, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	hasTUN, physIfIndex, physLocalIP, _ := currentTUNState()
	if !preferCleanDNS && !hasTUN {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, trimmed)
		if err != nil || len(addrs) == 0 {
			return nil, err
		}
		for _, a := range addrs {
			if !IsFakeIP(a.IP) {
				return a.IP, nil
			}
		}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, trimmed)
		if err == nil {
			for _, a := range addrs {
				if a.IP != nil && !IsFakeIP(a.IP) && !a.IP.IsLoopback() && !a.IP.IsUnspecified() {
					return a.IP, nil
				}
			}
		}
	}

	// 回退通过公共 TCP DNS（绑定物理出口网卡源地址与接口索引绕过 Fake-IP 劫持）获取真实公网地址
	for _, dnsServer := range []string{"223.5.5.5:53", "119.29.29.29:53", "1.1.1.1:53"} {
		dnsCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(dCtx context.Context, _, _ string) (net.Conn, error) {
				d := newPhysicalBypassDialer(1800*time.Millisecond, physIfIndex, physLocalIP)
				return d.DialContext(dCtx, "tcp4", dnsServer)
			},
		}
		addrs, err := resolver.LookupIPAddr(dnsCtx, trimmed)
		cancel()
		if err == nil {
			for _, a := range addrs {
				if a.IP != nil && !IsFakeIP(a.IP) {
					return a.IP, nil
				}
			}
		}
	}

	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, trimmed)
	if err != nil || len(addrs) == 0 {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("无法解析域名 %s", trimmed)
	}
	return addrs[0].IP, nil
}

// ShouldBypassTUNForTarget 判断当前直连目标是否应通过物理网卡绕过本地代理 TUN 虚拟网卡。
func ShouldBypassTUNForTarget(host string) bool {
	hasTUN, physIfIndex, physLocalIP, _ := currentTUNState()
	if !hasTUN || (physIfIndex <= 0 && physLocalIP == nil) {
		return false
	}
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return false
	}
	if ip := net.ParseIP(trimmed); ip != nil {
		return isPublicRoutableIPv4(ip)
	}
	return !strings.EqualFold(trimmed, "localhost")
}

func dialDirectTCPContext(ctx context.Context, address string, timeout time.Duration) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	host, portText, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		dialer := net.Dialer{Timeout: timeout}
		return dialer.DialContext(ctx, "tcp", address)
	}

	var bypassPermBlocked bool
	hasTUN, physIfIndex, physLocalIP, _ := currentTUNState()
	if hasTUN && (physIfIndex > 0 || physLocalIP != nil) {
		var targetIP net.IP
		if parsed := net.ParseIP(strings.TrimSpace(host)); parsed != nil {
			targetIP = parsed
		} else {
			resolveCtx, cancel := context.WithTimeout(ctx, minDuration(timeout, 4*time.Second))
			resolved, err := ResolveRealHostIP(resolveCtx, host, true)
			cancel()
			if err == nil {
				targetIP = resolved
			}
		}
		if targetIP != nil && isPublicRoutableIPv4(targetIP) {
			bypassDialer := newPhysicalBypassDialer(timeout, physIfIndex, physLocalIP)
			realTarget := net.JoinHostPort(targetIP.To4().String(), portText)
			conn, bypassErr := bypassDialer.DialContext(ctx, "tcp4", realTarget)
			if bypassErr == nil {
				return conn, nil
			}
			if isPlatformSocketPermissionBlocked(bypassErr) {
				bypassPermBlocked = true
			}
		}
	}

	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if bypassPermBlocked {
		return &tunFallbackConn{Conn: conn, bypassPermissionBlocked: true}, nil
	}
	return conn, nil
}

func minDuration(a, b time.Duration) time.Duration {
	if a > 0 && a < b {
		return a
	}
	return b
}

// StartDirectBypassForward 为直连 RDP 在检测到活跃 TUN 网卡时创建本地物理网卡绕过转发通道，使外部 mstsc.exe 免受 TUN 3389 封禁影响。
func StartDirectBypassForward(h Host, target string) (*TCPForward, int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, fmt.Errorf("创建 RDP 本地直连绕过通道失败: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	forward := &TCPForward{
		listener: listener,
		done:     make(chan struct{}),
		errors:   make(chan error, tcpForwardErrorBuffer),
		ctx:      ctx,
		cancel:   cancel,
		conns:    make(map[net.Conn]struct{}),
	}
	go forward.serveDirectBypass(h, target)
	return forward, listener.Addr().(*net.TCPAddr).Port, nil
}

func (f *TCPForward) serveDirectBypass(h Host, target string) {
	defer func() {
		f.workers.Wait()
		close(f.errors)
		close(f.done)
	}()
	keepAlivePeriod := rdpKeepAlivePeriod(h.KeepAlive)
	dialTimeout := time.Duration(max(h.Timeout, 12)) * time.Second
	for {
		local, err := f.listener.Accept()
		if err != nil {
			return
		}
		configureTCPConnectionWithKeepAlive(local, keepAlivePeriod)
		if !f.track(local) {
			_ = local.Close()
			return
		}
		f.workers.Add(1)
		go func(local net.Conn) {
			defer f.workers.Done()
			defer f.untrack(local)
			remoteConn, dialErr := dialDirectTCPContext(f.ctx, target, dialTimeout)
			if dialErr != nil {
				failures := f.consecutiveDialFailures.Add(1)
				if !f.hasEstablished.Load() || failures >= tcpForwardMaxTransientDialFail {
					f.reportError(fmt.Errorf("RDP 直连连接失败: %w", dialErr))
				}
				_ = local.Close()
				return
			}
			f.hasEstablished.Store(true)
			f.consecutiveDialFailures.Store(0)
			configureTCPConnectionWithKeepAlive(remoteConn, keepAlivePeriod)
			if !f.track(remoteConn) {
				_ = remoteConn.Close()
				return
			}
			defer local.Close()
			defer remoteConn.Close()
			defer f.untrack(remoteConn)
			var pairClosing syncOnceBool
			var wg sync.WaitGroup
			wg.Add(2)
			go f.copyBypassStream(&wg, remoteConn, local, &pairClosing)
			go f.copyBypassStream(&wg, local, remoteConn, &pairClosing)
			wg.Wait()
		}(local)
	}
}

type syncOnceBool struct {
	mu  sync.Mutex
	set bool
}

func (b *syncOnceBool) Mark() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.set {
		return false
	}
	b.set = true
	return true
}

func (f *TCPForward) copyBypassStream(wg *sync.WaitGroup, dst io.Writer, src io.Reader, closing *syncOnceBool) {
	defer wg.Done()
	bufPtr := tcpForwardBufferPool.Get().(*[]byte)
	defer tcpForwardBufferPool.Put(bufPtr)
	_, _ = io.CopyBuffer(dst, src, *bufPtr)
	if closing.Mark() {
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
	}
}

func explainTUNSSHHandshakeError(address string, localAddr net.Addr, bypassPermBlocked bool, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !strings.Contains(msg, "handshake failed: eof") && !strings.Contains(msg, "forcibly closed") {
		return err
	}
	hostOnly := address
	if h, _, splitErr := net.SplitHostPort(address); splitErr == nil {
		hostOnly = h
	}
	if bypassPermBlocked {
		return &ProxyPortBlockedError{
			Message: fmt.Sprintf("检测到本机代理软件同时开启了「TUN 虚拟网卡」与「内核防泄露熔断 (WFP)」，内核防火墙禁止其他程序走物理网卡直连，同时当前代理节点服务端主动封禁了 SSH 端口 (%s) 导致握手断开（EOF）。解决方法（任选其一）：1. 将代理软件切换为「系统代理」模式（关闭 TUN）即可自动直连；2. 在代理软件设置中关闭「防泄露熔断」；3. 在代理软件「自定义直连」中添加目标服务器 IP (%s)；原始错误: %v", address, hostOnly, err),
			Err:     err,
		}
	}
	var localIP net.IP
	if tcpAddr, ok := localAddr.(*net.TCPAddr); ok {
		localIP = tcpAddr.IP
	} else if localAddr != nil {
		if h, _, splitErr := net.SplitHostPort(localAddr.String()); splitErr == nil {
			localIP = net.ParseIP(h)
		}
	}
	if localIP != nil && IsProxyTUNCarrierIP(localIP) {
		return &ProxyPortBlockedError{
			Message: fmt.Sprintf("检测到连接被本机代理 TUN 虚拟网卡 (%s) 接管并在 SSH 握手前断开 (%s)，通常由于代理节点服务端封禁了 22 端口或产生节点自连回环；建议：1. 将代理软件切换为「系统代理」模式；2. 或在代理软件「自定义直连」中添加目标服务器 IP (%s)；原始错误: %v", localIP.String(), strconv.Quote(address), hostOnly, err),
			Err:     err,
		}
	}
	return err
}
