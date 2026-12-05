//go:build windows

package remote

import (
	"math/bits"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const ipUnicastIfOption = 31

var (
	modiphlpapi            = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIpForwardTable  = modiphlpapi.NewProc("GetIpForwardTable")
)

func bindIPv4InterfaceControl(ifIndex int) func(network, address string, c syscall.RawConn) error {
	if ifIndex <= 0 || ifIndex >= 0x01000000 {
		return nil
	}
	// Windows IP_UNICAST_IF 要求 IPv4 接口索引按网络字节序 (Big-Endian / 0.x.x.x) 传入。
	netOrderIndex := int(int32(bits.ReverseBytes32(uint32(ifIndex))))
	return func(network, _ string, c syscall.RawConn) error {
		if network != "tcp" && network != "tcp4" {
			return nil
		}
		var setErr error
		if err := c.Control(func(fd uintptr) {
			setErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIfOption, netOrderIndex)
		}); err != nil {
			return err
		}
		return setErr
	}
}

func detectPlatformTUNState() (bool, int, map[int]string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false, 0, nil
	}
	tunIfs := make(map[int]string)
	candidatePhysical := make(map[int]bool)

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, addrErr := iface.Addrs()
		if addrErr != nil {
			continue
		}
		hasValidIPv4 := false
		isTUN := isLikelyProxyTUNInterfaceName(iface.Name)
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
			hasValidIPv4 = true
			if IsProxyTUNCarrierIP(ip4) {
				isTUN = true
			}
		}
		if isTUN {
			tunIfs[iface.Index] = iface.Name
		} else if hasValidIPv4 && !isVirtualNonPhysicalInterfaceName(iface.Name) {
			candidatePhysical[iface.Index] = true
		}
	}

	if len(tunIfs) == 0 {
		return false, 0, nil
	}

	physIdx := findBestPhysicalDefaultRouteIfIndex(tunIfs, candidatePhysical)
	return true, physIdx, tunIfs
}

func findBestPhysicalDefaultRouteIfIndex(tunIfs map[int]string, candidatePhysical map[int]bool) int {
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
			break
		}
		count := int(buf[0])
		if count <= 0 || 1+count*14 > len(buf) {
			break
		}
		bestIf := 0
		bestMetric := uint32(0xffffffff)
		fallbackIf := 0
		fallbackMetric := uint32(0xffffffff)

		for i := 0; i < count; i++ {
			row := buf[1+i*14 : 1+(i+1)*14]
			dest := row[0]
			mask := row[1]
			nextHop := row[3]
			ifIndex := int(row[4])
			metric := row[9]
			// 仅匹配真实默认网关路由 0.0.0.0/0（排除 TUN 拆分的 0.0.0.0/1 与 128.0.0.0/1 路由及 TUN 接口本身）
			if dest != 0 || mask != 0 || nextHop == 0 || ifIndex <= 0 {
				continue
			}
			if _, isTUN := tunIfs[ifIndex]; isTUN {
				continue
			}
			if candidatePhysical[ifIndex] {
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
			return bestIf
		}
		if fallbackIf > 0 {
			return fallbackIf
		}
		break
	}
	for idx := range candidatePhysical {
		return idx
	}
	return 0
}
