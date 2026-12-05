//go:build !windows

package remote

import "syscall"

func bindIPv4InterfaceControl(_ int) func(network, address string, c syscall.RawConn) error {
	return nil
}

func detectPlatformTUNState() (bool, int, map[int]string) {
	return false, 0, nil
}
