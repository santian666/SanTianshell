//go:build windows

package main

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32DLL                  = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows            = user32DLL.NewProc("EnumWindows")
	procGetWindowThreadProcess = user32DLL.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible        = user32DLL.NewProc("IsWindowVisible")
	procIsIconic               = user32DLL.NewProc("IsIconic")
	procShowWindow             = user32DLL.NewProc("ShowWindow")
	procSetForegroundWindow    = user32DLL.NewProc("SetForegroundWindow")
)

const swRestore = 9

// focusProcessWindow 尝试将指定 PID 拥有的可见顶层窗口恢复并置于前台。
func focusProcessWindow(pid int) bool {
	if pid <= 0 {
		return false
	}
	targetPID := uint32(pid)
	var matched uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var winPID uint32
		procGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&winPID)))
		if winPID == targetPID {
			matched = hwnd
			return 0
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	if matched == 0 {
		return false
	}
	iconic, _, _ := procIsIconic.Call(matched)
	if iconic != 0 {
		procShowWindow.Call(matched, swRestore)
	}
	res, _, _ := procSetForegroundWindow.Call(matched)
	return res != 0 || matched != 0
}
