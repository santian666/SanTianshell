//go:build windows

package filedialog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modOle32    = windows.NewLazySystemDLL("ole32.dll")
	modShell32  = windows.NewLazySystemDLL("shell32.dll")
	modComdlg32 = windows.NewLazySystemDLL("comdlg32.dll")

	procEnumWindows                     = modUser32.NewProc("EnumWindows")
	procGetWindowThreadProcessId        = modUser32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible                 = modUser32.NewProc("IsWindowVisible")
	procGetWindow                       = modUser32.NewProc("GetWindow")
	procGetClassNameW                   = modUser32.NewProc("GetClassNameW")
	procEnableWindow                    = modUser32.NewProc("EnableWindow")
	procSetForegroundWindow             = modUser32.NewProc("SetForegroundWindow")
	procAllowSetForegroundWindow        = modUser32.NewProc("AllowSetForegroundWindow")
	procSetProcessDpiAwarenessContext   = modUser32.NewProc("SetProcessDpiAwarenessContext")

	procCoInitializeEx     = modOle32.NewProc("CoInitializeEx")
	procCoCreateInstance   = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree      = modOle32.NewProc("CoTaskMemFree")

	procSHCreateItemFromParsingName = modShell32.NewProc("SHCreateItemFromParsingName")
	procSHBrowseForFolderW          = modShell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW        = modShell32.NewProc("SHGetPathFromIDListW")

	procGetOpenFileNameW     = modComdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW     = modComdlg32.NewProc("GetSaveFileNameW")
	procCommDlgExtendedError = modComdlg32.NewProc("CommDlgExtendedError")
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1
	gwOwner                 = 4
	createNoWindow          = 0x08000000

	hrCancelled = 0x800704C7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)

	fosOverwritePrompt   = 0x00000002
	fosNoChangeDir       = 0x00000008
	fosPickFolders       = 0x00000020
	fosForceFileSystem   = 0x00000040
	fosAllowMultiSelect  = 0x00000200
	fosPathMustExist     = 0x00000800
	fosFileMustExist     = 0x00001000
	fosDontAddToRecent   = 0x02000000

	ofnHideReadOnly     = 0x00000004
	ofnNoChangeDir      = 0x00000008
	ofnEnableHook       = 0x00000020
	ofnAllowMultiSelect = 0x00000200
	ofnPathMustExist    = 0x00000800
	ofnFileMustExist    = 0x00001000
	ofnOverwritePrompt  = 0x00000002
	ofnExplorer         = 0x00080000
	ofnEnableSizing     = 0x00800000
	ofnDontAddToRecent  = 0x02000000

	bifReturnOnlyFSDirs = 0x00000001
	bifNewDialogStyle   = 0x00000040
	bifEditBox          = 0x00000010
)

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog  = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	clsidFileSaveDialog = windows.GUID{Data1: 0xC0B4E2F3, Data2: 0xBA21, Data3: 0x4773, Data4: [8]byte{0x8D, 0xBA, 0x33, 0x5E, 0xC9, 0x46, 0xEB, 0x8B}}
	iidIFileSaveDialog  = windows.GUID{Data1: 0x84BCCD23, Data2: 0x5FDE, Data3: 0x4CDB, Data4: [8]byte{0xAE, 0xA4, 0xAF, 0x64, 0xB8, 0x3D, 0x78, 0xAB}}
	iidIShellItem       = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

var (
	classicHookOnce sync.Once
	classicHookPtr  uintptr
)

func getClassicNoopHook() uintptr {
	classicHookOnce.Do(func() {
		classicHookPtr = windows.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
			return 0
		})
	})
	return classicHookPtr
}

// RunHelperIfRequested checks whether the current process was spawned as an isolated
// file-dialog worker (--santianshell-file-dialog). If so, it runs the dialog, writes JSON
// to stdout, and returns true so main() exits immediately without touching single-instance locks or Wails.
func RunHelperIfRequested(args []string) bool {
	isHelper := false
	for _, arg := range args {
		if arg == HelperArg {
			isHelper = true
			break
		}
	}
	if !isHelper {
		return false
	}

	runtime.LockOSThread()
	if procSetProcessDpiAwarenessContext.Find() == nil {
		// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
		_, _, _ = procSetProcessDpiAwarenessContext.Call(^uintptr(3))
	}

	rawInput, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		writeHelperResponse(helperResponse{Error: fmt.Sprintf("读取对话框参数失败: %v", err)})
		return true
	}
	var req helperRequest
	if err := json.Unmarshal(rawInput, &req); err != nil {
		writeHelperResponse(helperResponse{Error: fmt.Sprintf("解析对话框参数失败: %v", err)})
		return true
	}

	resp := executeDialogInHelper(req)
	writeHelperResponse(resp)
	return true
}

func writeHelperResponse(resp helperResponse) {
	data, _ := json.Marshal(resp)
	_, _ = os.Stdout.Write(data)
}

func OpenFile(_ context.Context, opts OpenOptions) (string, error) {
	resp, err := runOutOfProcessDialog(helperRequest{
		Mode:             modeOpenFile,
		Title:            opts.Title,
		DefaultDirectory: cleanExistingDirectory(opts.DefaultDirectory),
		DefaultFilename:  opts.DefaultFilename,
		Filters:          normalizeFilters(opts.Filters),
	})
	if err != nil {
		return "", err
	}
	if resp.Cancelled {
		return "", nil
	}
	return resp.Path, nil
}

func OpenMultipleFiles(_ context.Context, opts OpenOptions) ([]string, error) {
	resp, err := runOutOfProcessDialog(helperRequest{
		Mode:             modeOpenMulti,
		Title:            opts.Title,
		DefaultDirectory: cleanExistingDirectory(opts.DefaultDirectory),
		DefaultFilename:  opts.DefaultFilename,
		Filters:          normalizeFilters(opts.Filters),
	})
	if err != nil {
		return nil, err
	}
	if resp.Cancelled {
		return nil, nil
	}
	return resp.Paths, nil
}

func OpenDirectory(_ context.Context, opts OpenOptions) (string, error) {
	resp, err := runOutOfProcessDialog(helperRequest{
		Mode:             modeOpenDirectory,
		Title:            opts.Title,
		DefaultDirectory: cleanExistingDirectory(opts.DefaultDirectory),
		DefaultFilename:  opts.DefaultFilename,
	})
	if err != nil {
		return "", err
	}
	if resp.Cancelled {
		return "", nil
	}
	return resp.Path, nil
}

func SaveFile(_ context.Context, opts SaveOptions) (string, error) {
	resp, err := runOutOfProcessDialog(helperRequest{
		Mode:             modeSaveFile,
		Title:            opts.Title,
		DefaultDirectory: cleanExistingDirectory(opts.DefaultDirectory),
		DefaultFilename:  opts.DefaultFilename,
		Filters:          normalizeFilters(opts.Filters),
	})
	if err != nil {
		return "", err
	}
	if resp.Cancelled {
		return "", nil
	}
	return resp.Path, nil
}

func cleanExistingDirectory(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return ""
	}
	return abs
}

func normalizeFilters(filters []FileFilter) []FileFilter {
	if len(filters) == 0 {
		return []FileFilter{{DisplayName: "所有文件 (*.*)", Pattern: "*.*"}}
	}
	out := make([]FileFilter, 0, len(filters))
	for _, f := range filters {
		pattern := strings.TrimSpace(f.Pattern)
		if pattern == "" || pattern == "*" {
			pattern = "*.*"
		} else {
			parts := strings.Split(pattern, ";")
			for i, p := range parts {
				p = strings.TrimSpace(p)
				if p == "*" {
					p = "*.*"
				}
				parts[i] = p
			}
			pattern = strings.Join(parts, ";")
		}
		name := strings.TrimSpace(f.DisplayName)
		if name == "" {
			name = pattern
		}
		out = append(out, FileFilter{DisplayName: name, Pattern: pattern})
	}
	return out
}

func runOutOfProcessDialog(req helperRequest) (helperResponse, error) {
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return helperResponse{}, fmt.Errorf("无法定位当前程序路径: %w", err)
	}
	ownerHWND := findProcessMainWindow()
	req.OwnerHWND = uint64(ownerHWND)

	defer func() {
		if ownerHWND != 0 {
			_, _, _ = procEnableWindow.Call(ownerHWND, 1)
			_, _, _ = procSetForegroundWindow.Call(ownerHWND)
		}
	}()

	// Attempt 1: Modern Windows File Dialog isolated in helper process (outside Wails WndProc).
	resp, err := spawnDialogHelper(exePath, req)
	if err == nil {
		return resp, nil
	}

	// Attempt 2: If explorerframe.dll or a third-party shell extension crashed the helper process,
	// automatically fall back to classic comdlg32 (OFN_ENABLEHOOK bypasses explorerframe.dll).
	slog.Warn("现代文件对话框子进程异常退出，自动回退经典文件对话框", "模式", req.Mode, "错误", err)
	if ownerHWND != 0 {
		_, _, _ = procEnableWindow.Call(ownerHWND, 1)
	}
	req.ClassicFallback = true
	resp, fallbackErr := spawnDialogHelper(exePath, req)
	if fallbackErr != nil {
		return helperResponse{}, fmt.Errorf("打开文件选择窗口失败: %w", fallbackErr)
	}
	return resp, nil
}

func spawnDialogHelper(exePath string, req helperRequest) (helperResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return helperResponse{}, err
	}

	cmd := exec.Command(exePath, HelperArg)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNoWindow,
	}
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return helperResponse{}, err
	}
	if cmd.Process != nil && procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(uintptr(cmd.Process.Pid))
	}

	waitErr := cmd.Wait()
	outBytes := bytes.TrimSpace(stdout.Bytes())
	if waitErr != nil && len(outBytes) == 0 {
		errText := strings.TrimSpace(stderr.String())
		if errText != "" {
			return helperResponse{}, fmt.Errorf("%w: %s", waitErr, errText)
		}
		return helperResponse{}, waitErr
	}
	if len(outBytes) == 0 {
		return helperResponse{}, errors.New("文件对话框未返回结果")
	}

	var resp helperResponse
	if err := json.Unmarshal(outBytes, &resp); err != nil {
		return helperResponse{}, fmt.Errorf("解析文件对话框结果失败: %w", err)
	}
	if resp.Error != "" {
		return helperResponse{}, errors.New(resp.Error)
	}
	return resp, nil
}

var (
	enumWindowMu     sync.Mutex
	enumTargetPID    uint32
	enumFoundWails   uintptr
	enumFoundFallback uintptr
	enumWindowCBOnce sync.Once
	enumWindowCBPtr  uintptr
)

func getEnumWindowsCallback() uintptr {
	enumWindowCBOnce.Do(func() {
		enumWindowCBPtr = windows.NewCallback(func(hwnd, _ uintptr) uintptr {
			var pid uint32
			_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			if pid != enumTargetPID {
				return 1
			}
			visible, _, _ := procIsWindowVisible.Call(hwnd)
			if visible == 0 {
				return 1
			}
			owner, _, _ := procGetWindow.Call(hwnd, gwOwner)
			if owner != 0 {
				return 1
			}
			var classBuf [64]uint16
			n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&classBuf[0])), uintptr(len(classBuf)))
			if n > 0 && syscall.UTF16ToString(classBuf[:n]) == "wailsWindow" {
				enumFoundWails = hwnd
				return 0
			}
			if enumFoundFallback == 0 {
				enumFoundFallback = hwnd
			}
			return 1
		})
	})
	return enumWindowCBPtr
}

func findProcessMainWindow() uintptr {
	enumWindowMu.Lock()
	defer enumWindowMu.Unlock()
	enumTargetPID = uint32(os.Getpid())
	enumFoundWails = 0
	enumFoundFallback = 0
	_, _, _ = procEnumWindows.Call(getEnumWindowsCallback(), 0)
	if enumFoundWails != 0 {
		return enumFoundWails
	}
	return enumFoundFallback
}

func executeDialogInHelper(req helperRequest) helperResponse {
	_, _, _ = procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
	if req.ClassicFallback {
		return executeClassicDialog(req)
	}
	resp, err := executeModernCOMDialog(req)
	if err != nil {
		// If COM dialog creation or configuration returned an error without crashing, fall back to classic immediately.
		classicResp := executeClassicDialog(req)
		if classicResp.Error == "" {
			return classicResp
		}
		return helperResponse{Error: err.Error()}
	}
	return resp
}

type comFilterSpec struct {
	pszName *uint16
	pszSpec *uint16
}

type iFileOpenDialogVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	Show                uintptr
	SetFileTypes        uintptr
	SetFileTypeIndex    uintptr
	GetFileTypeIndex    uintptr
	Advise              uintptr
	Unadvise            uintptr
	SetOptions          uintptr
	GetOptions          uintptr
	SetDefaultFolder    uintptr
	SetFolder           uintptr
	GetFolder           uintptr
	GetCurrentSelection uintptr
	SetFileName         uintptr
	GetFileName         uintptr
	SetTitle            uintptr
	SetOkButtonLabel    uintptr
	SetFileNameLabel    uintptr
	GetResult           uintptr
	AddPlace            uintptr
	SetDefaultExtension uintptr
	Close               uintptr
	SetClientGuid       uintptr
	ClearClientData     uintptr
	SetFilter           uintptr
	GetResults          uintptr
	GetSelectedItems    uintptr
}

type comFileOpenDialog struct {
	vtbl *iFileOpenDialogVtbl
}

type iShellItemVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	BindToHandler  uintptr
	GetParent      uintptr
	GetDisplayName uintptr
	GetAttributes  uintptr
	Compare        uintptr
}

type comShellItem struct {
	vtbl *iShellItemVtbl
}

type iShellItemArrayVtbl struct {
	QueryInterface           uintptr
	AddRef                   uintptr
	Release                  uintptr
	BindToHandler            uintptr
	GetPropertyStore         uintptr
	GetPropertyDescriptionList uintptr
	GetAttributes            uintptr
	GetCount                 uintptr
	GetItemAt                uintptr
	EnumItems                uintptr
}

type comShellItemArray struct {
	vtbl *iShellItemArrayVtbl
}

func hrFailed(hr uintptr) bool {
	return int32(uint32(hr)) < 0
}

func hrErr(prefix string, hr uintptr) error {
	return fmt.Errorf("%s (HRESULT 0x%08X)", prefix, uint32(hr))
}

func executeModernCOMDialog(req helperRequest) (helperResponse, error) {
	var clsid, iid *windows.GUID
	if req.Mode == modeSaveFile {
		clsid = &clsidFileSaveDialog
		iid = &iidIFileSaveDialog
	} else {
		clsid = &clsidFileOpenDialog
		iid = &iidIFileOpenDialog
	}

	var dlg *comFileOpenDialog
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&dlg)),
	)
	if hrFailed(hr) || dlg == nil {
		return helperResponse{}, hrErr("创建文件对话框组件失败", hr)
	}
	defer syscall.SyscallN(dlg.vtbl.Release, uintptr(unsafe.Pointer(dlg)))

	var opts uint32
	hr, _, _ = syscall.SyscallN(dlg.vtbl.GetOptions, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&opts)))
	if hrFailed(hr) {
		return helperResponse{}, hrErr("读取对话框选项失败", hr)
	}
	opts |= fosForceFileSystem | fosNoChangeDir | fosDontAddToRecent
	switch req.Mode {
	case modeOpenDirectory:
		opts |= fosPickFolders | fosPathMustExist
	case modeOpenMulti:
		opts |= fosAllowMultiSelect | fosFileMustExist | fosPathMustExist
	case modeSaveFile:
		opts |= fosOverwritePrompt | fosPathMustExist
	default:
		opts |= fosFileMustExist | fosPathMustExist
	}
	hr, _, _ = syscall.SyscallN(dlg.vtbl.SetOptions, uintptr(unsafe.Pointer(dlg)), uintptr(opts))
	if hrFailed(hr) {
		return helperResponse{}, hrErr("设置对话框选项失败", hr)
	}

	if req.Title != "" {
		if titlePtr, err := windows.UTF16PtrFromString(req.Title); err == nil {
			_, _, _ = syscall.SyscallN(dlg.vtbl.SetTitle, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(titlePtr)))
			runtime.KeepAlive(titlePtr)
		}
	}

	if dir := cleanExistingDirectory(req.DefaultDirectory); dir != "" {
		if dirPtr, err := windows.UTF16PtrFromString(dir); err == nil {
			var folderItem *comShellItem
			sHR, _, _ := procSHCreateItemFromParsingName.Call(
				uintptr(unsafe.Pointer(dirPtr)),
				0,
				uintptr(unsafe.Pointer(&iidIShellItem)),
				uintptr(unsafe.Pointer(&folderItem)),
			)
			runtime.KeepAlive(dirPtr)
			if !hrFailed(sHR) && folderItem != nil {
				_, _, _ = syscall.SyscallN(dlg.vtbl.SetFolder, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(folderItem)))
				_, _, _ = syscall.SyscallN(folderItem.vtbl.Release, uintptr(unsafe.Pointer(folderItem)))
			}
		}
	}

	if req.DefaultFilename != "" {
		if namePtr, err := windows.UTF16PtrFromString(req.DefaultFilename); err == nil {
			_, _, _ = syscall.SyscallN(dlg.vtbl.SetFileName, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(namePtr)))
			runtime.KeepAlive(namePtr)
		}
	}

	if req.Mode != modeOpenDirectory {
		filters := normalizeFilters(req.Filters)
		specs := make([]comFilterSpec, 0, len(filters))
		keepAlive := make([][]uint16, 0, len(filters)*2)
		for _, f := range filters {
			nSlice, err1 := windows.UTF16FromString(f.DisplayName)
			pSlice, err2 := windows.UTF16FromString(f.Pattern)
			if err1 != nil || err2 != nil {
				continue
			}
			keepAlive = append(keepAlive, nSlice, pSlice)
			specs = append(specs, comFilterSpec{
				pszName: &nSlice[0],
				pszSpec: &pSlice[0],
			})
		}
		if len(specs) > 0 {
			hr, _, _ = syscall.SyscallN(
				dlg.vtbl.SetFileTypes,
				uintptr(unsafe.Pointer(dlg)),
				uintptr(len(specs)),
				uintptr(unsafe.Pointer(&specs[0])),
			)
			runtime.KeepAlive(specs)
			runtime.KeepAlive(keepAlive)
			if !hrFailed(hr) {
				_, _, _ = syscall.SyscallN(dlg.vtbl.SetFileTypeIndex, uintptr(unsafe.Pointer(dlg)), 1)
			}
		}
		if req.Mode == modeSaveFile {
			defExt := defaultExtensionFromRequest(req)
			if defExt != "" {
				if extPtr, err := windows.UTF16PtrFromString(defExt); err == nil {
					_, _, _ = syscall.SyscallN(dlg.vtbl.SetDefaultExtension, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(extPtr)))
					runtime.KeepAlive(extPtr)
				}
			}
		}
	}

	hr, _, _ = syscall.SyscallN(dlg.vtbl.Show, uintptr(unsafe.Pointer(dlg)), uintptr(req.OwnerHWND))
	if uint32(hr) == hrCancelled {
		return helperResponse{Cancelled: true}, nil
	}
	if hrFailed(hr) {
		return helperResponse{}, hrErr("显示文件对话框失败", hr)
	}

	if req.Mode == modeOpenMulti {
		var arr *comShellItemArray
		hr, _, _ = syscall.SyscallN(dlg.vtbl.GetResults, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&arr)))
		if hrFailed(hr) || arr == nil {
			return helperResponse{Cancelled: true}, nil
		}
		defer syscall.SyscallN(arr.vtbl.Release, uintptr(unsafe.Pointer(arr)))

		var count uint32
		hr, _, _ = syscall.SyscallN(arr.vtbl.GetCount, uintptr(unsafe.Pointer(arr)), uintptr(unsafe.Pointer(&count)))
		if hrFailed(hr) || count == 0 {
			return helperResponse{Cancelled: true}, nil
		}
		paths := make([]string, 0, count)
		for i := uint32(0); i < count; i++ {
			var item *comShellItem
			hr, _, _ = syscall.SyscallN(arr.vtbl.GetItemAt, uintptr(unsafe.Pointer(arr)), uintptr(i), uintptr(unsafe.Pointer(&item)))
			if hrFailed(hr) || item == nil {
				continue
			}
			p, pErr := shellItemPath(item)
			_, _, _ = syscall.SyscallN(item.vtbl.Release, uintptr(unsafe.Pointer(item)))
			if pErr == nil && p != "" {
				paths = append(paths, p)
			}
		}
		if len(paths) == 0 {
			return helperResponse{Cancelled: true}, nil
		}
		return helperResponse{Paths: paths}, nil
	}

	var item *comShellItem
	hr, _, _ = syscall.SyscallN(dlg.vtbl.GetResult, uintptr(unsafe.Pointer(dlg)), uintptr(unsafe.Pointer(&item)))
	if hrFailed(hr) || item == nil {
		return helperResponse{Cancelled: true}, nil
	}
	defer syscall.SyscallN(item.vtbl.Release, uintptr(unsafe.Pointer(item)))
	path, err := shellItemPath(item)
	if err != nil || path == "" {
		return helperResponse{Cancelled: true}, err
	}
	return helperResponse{Path: path}, nil
}

func shellItemPath(item *comShellItem) (string, error) {
	const sigdnFileSysPath = 0x80058000
	var strPtr *uint16
	hr, _, _ := syscall.SyscallN(
		item.vtbl.GetDisplayName,
		uintptr(unsafe.Pointer(item)),
		sigdnFileSysPath,
		uintptr(unsafe.Pointer(&strPtr)),
	)
	if hrFailed(hr) || strPtr == nil {
		return "", hrErr("读取所选文件路径失败", hr)
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(strPtr)))
	return windows.UTF16PtrToString(strPtr), nil
}

func defaultExtensionFromRequest(req helperRequest) string {
	if ext := strings.TrimPrefix(filepath.Ext(strings.TrimSpace(req.DefaultFilename)), "."); ext != "" {
		return ext
	}
	if len(req.Filters) > 0 {
		first := strings.Split(req.Filters[0].Pattern, ";")[0]
		first = strings.TrimSpace(strings.TrimPrefix(first, "*."))
		if first != "" && first != "*" {
			return first
		}
	}
	return ""
}

// openFileNameW matches Win32 OPENFILENAMEW on 64-bit and 32-bit Windows.
type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

func buildOFNFilterUTF16(filters []FileFilter) []uint16 {
	normalized := normalizeFilters(filters)
	var out []uint16
	for _, f := range normalized {
		out = append(out, utf16.Encode([]rune(f.DisplayName))...)
		out = append(out, 0)
		out = append(out, utf16.Encode([]rune(f.Pattern))...)
		out = append(out, 0)
	}
	out = append(out, 0)
	return out
}

func parseOFNMultiSelectBuffer(buf []uint16) []string {
	var parts []string
	start := 0
	for i := 0; i < len(buf); i++ {
		if buf[i] == 0 {
			if i == start {
				break
			}
			parts = append(parts, string(utf16.Decode(buf[start:i])))
			start = i + 1
		}
	}
	if len(parts) == 0 {
		return nil
	}
	if len(parts) == 1 {
		return parts
	}
	dir := parts[0]
	out := make([]string, 0, len(parts)-1)
	for _, name := range parts[1:] {
		out = append(out, filepath.Join(dir, name))
	}
	return out
}

func executeClassicDialog(req helperRequest) helperResponse {
	if req.Mode == modeOpenDirectory {
		return executeClassicFolderDialog(req)
	}

	fileBuf := make([]uint16, 65536)
	if name := strings.TrimSpace(req.DefaultFilename); name != "" {
		encoded := utf16.Encode([]rune(name))
		if len(encoded) < len(fileBuf)-2 {
			copy(fileBuf, encoded)
		}
	}

	filterBuf := buildOFNFilterUTF16(req.Filters)
	var ofn openFileNameW
	ofn.lStructSize = uint32(unsafe.Sizeof(ofn))
	ofn.hwndOwner = uintptr(req.OwnerHWND)
	ofn.lpstrFilter = &filterBuf[0]
	ofn.nFilterIndex = 1
	ofn.lpstrFile = &fileBuf[0]
	ofn.nMaxFile = uint32(len(fileBuf))
	ofn.lpfnHook = getClassicNoopHook()
	ofn.flags = ofnExplorer | ofnEnableHook | ofnNoChangeDir | ofnDontAddToRecent | ofnHideReadOnly | ofnEnableSizing

	var titlePtr, dirPtr, defExtPtr *uint16
	if req.Title != "" {
		if p, err := windows.UTF16PtrFromString(req.Title); err == nil {
			titlePtr = p
			ofn.lpstrTitle = titlePtr
		}
	}
	if dir := cleanExistingDirectory(req.DefaultDirectory); dir != "" {
		if p, err := windows.UTF16PtrFromString(dir); err == nil {
			dirPtr = p
			ofn.lpstrInitialDir = dirPtr
		}
	}
	if req.Mode == modeSaveFile {
		ofn.flags |= ofnOverwritePrompt | ofnPathMustExist
		if defExt := defaultExtensionFromRequest(req); defExt != "" {
			if p, err := windows.UTF16PtrFromString(defExt); err == nil {
				defExtPtr = p
				ofn.lpstrDefExt = defExtPtr
			}
		}
	} else {
		ofn.flags |= ofnFileMustExist | ofnPathMustExist
		if req.Mode == modeOpenMulti {
			ofn.flags |= ofnAllowMultiSelect
		}
	}

	var ok uintptr
	if req.Mode == modeSaveFile {
		ok, _, _ = procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	} else {
		ok, _, _ = procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	}
	runtime.KeepAlive(fileBuf)
	runtime.KeepAlive(filterBuf)
	runtime.KeepAlive(titlePtr)
	runtime.KeepAlive(dirPtr)
	runtime.KeepAlive(defExtPtr)

	if ok == 0 {
		extErr, _, _ := procCommDlgExtendedError.Call()
		if extErr != 0 {
			return helperResponse{Error: fmt.Sprintf("经典文件对话框失败 (错误码 0x%X)", uint32(extErr))}
		}
		return helperResponse{Cancelled: true}
	}

	if req.Mode == modeOpenMulti {
		paths := parseOFNMultiSelectBuffer(fileBuf)
		if len(paths) == 0 {
			return helperResponse{Cancelled: true}
		}
		return helperResponse{Paths: paths}
	}
	path := windows.UTF16ToString(fileBuf)
	if path == "" {
		return helperResponse{Cancelled: true}
	}
	return helperResponse{Path: path}
}

func executeClassicFolderDialog(req helperRequest) helperResponse {
	displayBuf := make([]uint16, windows.MAX_PATH)
	var bi browseInfoW
	bi.hwndOwner = uintptr(req.OwnerHWND)
	bi.pszDisplayName = &displayBuf[0]
	bi.ulFlags = bifReturnOnlyFSDirs | bifNewDialogStyle | bifEditBox
	var titlePtr *uint16
	if req.Title != "" {
		if p, err := windows.UTF16PtrFromString(req.Title); err == nil {
			titlePtr = p
			bi.lpszTitle = titlePtr
		}
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	runtime.KeepAlive(displayBuf)
	runtime.KeepAlive(titlePtr)
	if pidl == 0 {
		return helperResponse{Cancelled: true}
	}
	defer procCoTaskMemFree.Call(pidl)

	pathBuf := make([]uint16, 32768)
	ok, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if ok == 0 {
		return helperResponse{Cancelled: true}
	}
	path := windows.UTF16ToString(pathBuf)
	if path == "" {
		return helperResponse{Cancelled: true}
	}
	return helperResponse{Path: path}
}
