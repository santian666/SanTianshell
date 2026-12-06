//go:build windows

package remote

import (
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ipUnicastIfOption   = 31
	ipv6ProtoNumber     = 41
	ipv6UnicastIfOption = 31
	splitRouteMaskV4LE  = 0x00000080 // 128.0.0.0 (/1) in little-endian memory layout
)

var (
	modiphlpapi           = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIpForwardTable = modiphlpapi.NewProc("GetIpForwardTable")
)

func bindIPv4InterfaceControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	if ifIndex <= 0 || ifIndex >= 0x01000000 {
		return nil
	}
	return func(network, _ string, c syscall.RawConn) error {
		return c.Control(func(fd uintptr) {
			switch network {
			case "tcp6", "udp6":
				var idxLE [4]byte
				binary.LittleEndian.PutUint32(idxLE[:], uint32(ifIndex))
				_ = windows.Setsockopt(windows.Handle(fd), ipv6ProtoNumber, ipv6UnicastIfOption, &idxLE[0], 4)
			default:
				// Windows Winsock IP_UNICAST_IF (IPv4) requires network byte order (Big-Endian).
				var idxBE [4]byte
				binary.BigEndian.PutUint32(idxBE[:], uint32(ifIndex))
				_ = windows.Setsockopt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIfOption, &idxBE[0], 4)
			}
		})
	}
}

func isPlatformSocketPermissionBlocked(err error) bool {
	return errors.Is(err, windows.WSAEACCES) || errors.Is(err, syscall.EACCES)
}

type windowsAdapterCandidate struct {
	ifIndex  int
	ifType   uint32
	name     string
	desc     string
	localIP4 net.IP
	isTUN    bool
}

func detectPlatformTUNState() (bool, int, net.IP, map[int]string) {
	tunIfs := make(map[int]string)
	candidates := make(map[int]windowsAdapterCandidate)
	vpnExcluded := make(map[int]bool)

	loadedAdapters := false
	var size uint32
	if err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_ALL_INTERFACES, 0, nil, &size); err == windows.ERROR_BUFFER_OVERFLOW && size > 0 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		if err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_ALL_INTERFACES, 0, first, &size); err == nil {
			loadedAdapters = true
			for adapter := first; adapter != nil; adapter = adapter.Next {
				if adapter.OperStatus != windows.IfOperStatusUp || adapter.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
					continue
				}
				idx := int(adapter.IfIndex)
				if idx <= 0 {
					continue
				}
				name := strings.TrimSpace(windows.UTF16PtrToString(adapter.FriendlyName))
				desc := strings.TrimSpace(windows.UTF16PtrToString(adapter.Description))
				if isTrustedMeshOrCorporateVPN(name) || isTrustedMeshOrCorporateVPN(desc) {
					vpnExcluded[idx] = true
					continue
				}
				isTUN := isLikelyProxyTUNInterfaceName(name) || isLikelyProxyTUNInterfaceName(desc)
				var validIP4 net.IP
				for uni := adapter.FirstUnicastAddress; uni != nil; uni = uni.Next {
					ip := uni.Address.IP()
					if ip == nil {
						continue
					}
					ip4 := ip.To4()
					if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
						continue
					}
					if IsProxyTUNCarrierIP(ip4) {
						isTUN = true
						continue
					}
					if validIP4 == nil {
						validIP4 = append(net.IP(nil), ip4...)
					}
				}
				if isTUN {
					label := name
					if label == "" {
						label = desc
					}
					tunIfs[idx] = label
					continue
				}
				if validIP4 != nil && !isVirtualNonPhysicalInterfaceName(name) && !isVirtualNonPhysicalInterfaceName(desc) {
					candidates[idx] = windowsAdapterCandidate{
						ifIndex:  idx,
						ifType:   adapter.IfType,
						name:     name,
						desc:     desc,
						localIP4: validIP4,
					}
				}
			}
		}
	}

	if !loadedAdapters {
		ifaces, err := net.Interfaces()
		if err != nil {
			return false, 0, nil, nil
		}
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Index <= 0 {
				continue
			}
			if isTrustedMeshOrCorporateVPN(iface.Name) {
				vpnExcluded[iface.Index] = true
				continue
			}
			addrs, addrErr := iface.Addrs()
			if addrErr != nil {
				continue
			}
			isTUN := isLikelyProxyTUNInterfaceName(iface.Name)
			var validIP4 net.IP
			for _, addr := range addrs {
				var ip net.IP
				switch v := addr.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				ip4 := ip.To4()
				if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
					continue
				}
				if IsProxyTUNCarrierIP(ip4) {
					isTUN = true
					continue
				}
				if validIP4 == nil {
					validIP4 = append(net.IP(nil), ip4...)
				}
			}
			if isTUN {
				tunIfs[iface.Index] = iface.Name
			} else if validIP4 != nil && !isVirtualNonPhysicalInterfaceName(iface.Name) {
				candidates[iface.Index] = windowsAdapterCandidate{
					ifIndex:  iface.Index,
					name:     iface.Name,
					localIP4: validIP4,
				}
			}
		}
	}

	bestPhysIdx, splitTUNIfs := inspectWindowsIPv4ForwardTable(tunIfs, candidates, vpnExcluded)
	for idx, label := range splitTUNIfs {
		if _, exists := tunIfs[idx]; !exists {
			tunIfs[idx] = label
			delete(candidates, idx)
		}
	}

	if len(tunIfs) == 0 {
		return false, 0, nil, nil
	}

	if bestPhysIdx > 0 {
		if c, ok := candidates[bestPhysIdx]; ok && c.localIP4 != nil {
			return true, c.ifIndex, c.localIP4, tunIfs
		}
		if ip4 := lookupInterfaceIPv4ByIndex(bestPhysIdx); ip4 != nil {
			return true, bestPhysIdx, ip4, tunIfs
		}
	}

	// 优先选择以太网 (IfType=6) 或 Wi-Fi (IfType=71) 活跃物理网卡
	for _, c := range candidates {
		if (c.ifType == 6 || c.ifType == 71) && c.localIP4 != nil {
			return true, c.ifIndex, c.localIP4, tunIfs
		}
	}
	for _, c := range candidates {
		if c.localIP4 != nil {
			return true, c.ifIndex, c.localIP4, tunIfs
		}
	}
	return true, 0, nil, tunIfs
}

func lookupInterfaceIPv4ByIndex(ifIndex int) net.IP {
	ifi, err := net.InterfaceByIndex(ifIndex)
	if err != nil || ifi == nil {
		return nil
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() && !ip4.IsLinkLocalUnicast() && !IsProxyTUNCarrierIP(ip4) {
			return append(net.IP(nil), ip4...)
		}
	}
	return nil
}

func inspectWindowsIPv4ForwardTable(
	knownTUN map[int]string,
	candidates map[int]windowsAdapterCandidate,
	vpnExcluded map[int]bool,
) (int, map[int]string) {
	splitTUN := make(map[int]string)
	var byteSize uint32 = 16 * 1024
	for attempt := 0; attempt < 3; attempt++ {
		wordLen := int(byteSize/4) + 32
		buf := make([]uint32, wordLen)
		ret, _, _ := procGetIpForwardTable.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&byteSize)),
			0,
		)
		if ret == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if ret != 0 {
			return 0, splitTUN
		}
		count := int(buf[0])
		if count <= 0 || 1+count*14 > len(buf) {
			return 0, splitTUN
		}

		// 第一轮识别代理软件常用的 0.0.0.0/1 劫持路由网卡
		for i := 0; i < count; i++ {
			row := buf[1+i*14 : 1+(i+1)*14]
			dest := row[0]
			mask := row[1]
			ifIndex := int(row[4])
			if ifIndex <= 0 || vpnExcluded[ifIndex] {
				continue
			}
			if dest == 0 && mask == splitRouteMaskV4LE {
				if _, already := knownTUN[ifIndex]; !already {
					splitTUN[ifIndex] = "split-route-tun"
				}
			}
		}

		bestIf := 0
		bestMetric := uint32(0xffffffff)
		fallbackIf := 0
		fallbackMetric := uint32(0xffffffff)

		// 第二轮查找真实默认网关路由 0.0.0.0/0（排除 TUN 接口本身）
		for i := 0; i < count; i++ {
			row := buf[1+i*14 : 1+(i+1)*14]
			dest := row[0]
			mask := row[1]
			nextHop := row[3]
			ifIndex := int(row[4])
			metric := row[9]
			if dest != 0 || mask != 0 || ifIndex <= 0 {
				continue
			}
			if _, isTUN := knownTUN[ifIndex]; isTUN {
				continue
			}
			if _, isSplitTUN := splitTUN[ifIndex]; isSplitTUN {
				continue
			}
			if _, ok := candidates[ifIndex]; ok && nextHop != 0 {
				if bestIf == 0 || metric < bestMetric {
					bestIf = ifIndex
					bestMetric = metric
				}
			} else if fallbackIf == 0 || metric < fallbackMetric {
				fallbackIf = ifIndex
				fallbackMetric = metric
			}
		}
		if bestIf > 0 {
			return bestIf, splitTUN
		}
		return fallbackIf, splitTUN
	}
	return 0, splitTUN
}
