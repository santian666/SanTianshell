//go:build !windows

package remote

import (
	"errors"
	"net"
	"syscall"
)

func bindIPv4InterfaceControl(_ int) func(network, address string, c syscall.RawConn) error {
	return nil
}

func isPlatformSocketPermissionBlocked(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)
}

func detectPlatformTUNState() (bool, int, net.IP, map[int]string) {
	return false, 0, nil, nil
}
