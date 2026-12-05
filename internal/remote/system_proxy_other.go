//go:build !windows

package remote

func readPlatformSystemProxy() SystemProxyInfo {
	return SystemProxyInfo{}
}
