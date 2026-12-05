//go:build windows

package remote

import (
	"golang.org/x/sys/windows/registry"
)

func readPlatformSystemProxy() SystemProxyInfo {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return SystemProxyInfo{}
	}
	defer key.Close()

	enabled, _, err := key.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return SystemProxyInfo{}
	}
	raw, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return SystemProxyInfo{}
	}
	return ParseSystemProxyValue(raw)
}
