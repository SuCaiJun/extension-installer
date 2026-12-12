//go:build windows

package platform

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const createNoWindow uint32 = 0x08000000

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
var postMessage = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")

type browserWindows struct {
	pids    map[uint32]bool
	handles []windows.HWND
	err     error
}

// EnumWindows 同步调用，复用一个回调，避免每次请求都分配永久的 Windows 回调槽
var collectBrowserWindow = windows.NewCallback(func(hwnd windows.HWND, list *browserWindows) uintptr {
	if windows.IsWindowVisible(hwnd) {
		var pid uint32
		_, err := windows.GetWindowThreadProcessId(hwnd, &pid)
		if err != nil && !errors.Is(err, windows.ERROR_INVALID_WINDOW_HANDLE) {
			list.err = err
			return 0
		}
		if list.pids[pid] {
			list.handles = append(list.handles, hwnd)
		}
	}
	return 1
})

func closeBrowserWindows(ctx context.Context, image string) error {
	const wmClose = 0x0010
	session, err := currentSession()
	if err != nil {
		return err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	list := &browserWindows{pids: make(map[uint32]bool)}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), image) {
			continue
		}
		var owner uint32
		if err := windows.ProcessIdToSessionId(entry.ProcessID, &owner); err != nil {
			if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
				continue
			}
			return err
		}
		if owner == session {
			list.pids[entry.ProcessID] = true
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	// Windows 回调期间保存的是原始地址，不能让回调写入已经移动的 Go 栈
	var pin runtime.Pinner
	pin.Pin(list)
	defer pin.Unpin()
	if err := windows.EnumWindows(collectBrowserWindow, unsafe.Pointer(list)); err != nil {
		return errors.Join(list.err, err)
	}
	for _, hwnd := range list.handles {
		if err := ctx.Err(); err != nil {
			return err
		}
		// 窗口枚举后可能关闭或复用，再核对所属进程。WM_CLOSE 允许浏览器自行提示保存
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
			if errors.Is(err, windows.ERROR_INVALID_WINDOW_HANDLE) {
				continue
			}
			return err
		}
		if list.pids[pid] {
			if ok, _, err := postMessage.Call(uintptr(hwnd), wmClose, 0, 0); ok == 0 && !errors.Is(err, windows.ERROR_INVALID_WINDOW_HANDLE) {
				return fmt.Errorf("请求 %s 正常退出失败：%w", image, err)
			}
		}
	}
	return ctx.Err()
}

func configureHiddenWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func currentSession() (uint32, error) {
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return 0, fmt.Errorf("读取当前 Windows 会话失败：%w", err)
	}
	return session, nil
}

func ShowStartupError(err error) {
	title := windows.StringToUTF16Ptr("Steam Buff 扩展安装器启动失败")
	message := windows.StringToUTF16Ptr("无法打开安装器窗口。请查看以下错误：\r\n\r\n" + strings.ReplaceAll(err.Error(), "\x00", ""))
	windows.MessageBox(0, message, title, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}

func StartupDiagnosticLocation() (dir, advice string, err error) {
	const mediumIntegrityRID = 0x2000 // SECURITY_MANDATORY_MEDIUM_RID
	token := windows.GetCurrentProcessToken()
	var size uint32
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &size); err != windows.ERROR_INSUFFICIENT_BUFFER {
		return "", "", fmt.Errorf("查询安装器权限失败：%w", err)
	}
	buffer := make([]byte, size)
	if err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buffer[0], size, &size); err != nil {
		return "", "", fmt.Errorf("读取安装器权限失败：%w", err)
	}
	label := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buffer[0]))
	if label.Label.Sid.SubAuthority(0) >= mediumIntegrityRID {
		return os.TempDir(), "", nil
	}

	advice = "Windows 以低完整性启动了此安装器。请将安装包解压到普通本地用户文件夹，再双击安装器。"
	dir, err = windows.KnownFolderPath(windows.FOLDERID_LocalAppDataLow, windows.KF_FLAG_CREATE)
	if err != nil {
		return "", advice, fmt.Errorf("定位当前用户的 LocalLow 目录失败：%w", err)
	}
	return dir, advice, nil
}

func inspectSteamProcesses(ctx context.Context, dir string, includeWebHelpers bool) (steamProcesses, error) {
	var state steamProcesses
	if err := ctx.Err(); err != nil {
		return state, err
	}
	session, err := currentSession()
	if err != nil {
		return state, err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return state, fmt.Errorf("读取 Steam 进程状态失败：%w", err)
	}
	defer windows.CloseHandle(snapshot)
	steamExe := filepath.Join(dir, steamImage)
	var webHelperPIDs []uint32
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		main := strings.EqualFold(name, steamImage)
		if !main && !(includeWebHelpers && strings.EqualFold(name, steamWebHelperImage)) {
			continue
		}
		var processSession uint32
		if sessionErr := windows.ProcessIdToSessionId(entry.ProcessID, &processSession); sessionErr != nil {
			if errors.Is(sessionErr, windows.ERROR_INVALID_PARAMETER) {
				continue // 进程在快照之后已退出
			}
			return state, fmt.Errorf("读取 Steam 进程会话失败：%w", sessionErr)
		}
		if processSession != session {
			continue
		}
		if !main {
			webHelperPIDs = append(webHelperPIDs, entry.ProcessID)
			continue
		}
		path, pathErr := processImage(entry.ProcessID)
		if pathErr != nil {
			if errors.Is(pathErr, windows.ERROR_INVALID_PARAMETER) {
				continue
			}
			return state, fmt.Errorf("读取 Steam 进程路径失败：%w", pathErr)
		}
		if strings.EqualFold(steamExe, path) {
			return steamProcesses{mainRunning: true}, ctx.Err()
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return state, fmt.Errorf("读取 Steam 进程状态失败：%w", err)
	}
	for _, pid := range webHelperPIDs {
		path, err := processImage(pid)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue
		}
		if err != nil {
			return state, fmt.Errorf("读取 Steam 网页助手路径失败（PID %d）：%w", pid, err)
		}
		if isSteamClientWebHelper(dir, path) {
			state.webHelpers = append(state.webHelpers, pid)
		}
	}
	return state, ctx.Err()
}

func terminateSteamWebHelpers(ctx context.Context, dir string, pids []uint32) error {
	session, err := currentSession()
	if err != nil {
		return err
	}
	type webHelper struct {
		pid    uint32
		handle windows.Handle
	}
	var targets []webHelper
	defer func() {
		for _, target := range targets {
			windows.CloseHandle(target.handle)
		}
	}()
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := openSteamWebHelper(dir, session, pid)
		if err != nil {
			return fmt.Errorf("无法结束 Steam 网页助手（PID %d），请在任务管理器结束后重试：%w", pid, err)
		}
		if h != 0 {
			targets = append(targets, webHelper{pid: pid, handle: h})
		}
	}
	if len(targets) == 0 {
		return ctx.Err()
	}
	// 所有待清理进程均已持有句柄，再复查主进程，避免清理期间误关新实例的助手
	state, err := inspectSteamProcesses(ctx, dir, false)
	if err != nil {
		return err
	}
	if state.mainRunning {
		return errSteamReopened
	}
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := terminateSteamWebHelper(target.handle); err != nil {
			return fmt.Errorf("无法结束 Steam 网页助手（PID %d），请在任务管理器结束后重试：%w", target.pid, err)
		}
	}
	return nil
}

func openSteamWebHelper(dir string, session, pid uint32) (result windows.Handle, err error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return 0, nil // 网页助手已退出
	}
	if err != nil {
		return 0, err
	}
	defer func() {
		if result == 0 {
			windows.CloseHandle(h)
		}
	}()
	path, err := processImagePath(h)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var processSession uint32
	if err := windows.ProcessIdToSessionId(pid, &processSession); err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return 0, nil
		}
		return 0, err
	}
	if processSession != session || !isSteamClientWebHelper(dir, path) {
		return 0, nil
	}
	return h, nil
}

func terminateSteamWebHelper(h windows.Handle) error {
	err := windows.TerminateProcess(h, 1)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	// TerminateProcess 对已经停止的进程也返回拒绝访问，通过句柄确认是否已退出
	result, waitErr := windows.WaitForSingleObject(h, 0)
	if waitErr == nil && result == windows.WAIT_OBJECT_0 {
		return nil
	}
	return errors.Join(err, waitErr)
}

func processImage(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return processImagePath(h)
}

func processImagePath(h windows.Handle) (string, error) {
	path := make([]uint16, 32768)
	size := uint32(len(path))
	if err := windows.QueryFullProcessImageName(h, 0, &path[0], &size); err != nil {
		return "", err
	}
	return filepath.Clean(windows.UTF16ToString(path[:size])), nil
}

func isSteamWebHelper(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel) && strings.EqualFold(filepath.Base(rel), steamWebHelperImage)
}

func isSteamClientWebHelper(dir, path string) bool {
	buildDir := filepath.Dir(path)
	if !strings.EqualFold(filepath.Dir(buildDir), filepath.Join(dir, "bin", "cef")) ||
		!strings.EqualFold(filepath.Base(path), steamWebHelperImage) {
		return false
	}
	switch strings.ToLower(filepath.Base(buildDir)) {
	case "cef.win64", "cef.win7x64", "cef.win7":
		return true
	default:
		return false
	}
}

// CheckSteamCEFPort 核对 127.0.0.1 上的 IPv4 监听者属于当前 Steam，避免连接其他程序的调试端口
func CheckSteamCEFPort(port uint16) error {
	owners, err := loopbackListeners(port)
	if err != nil {
		return err
	}
	if len(owners) == 0 {
		return ErrCEFNotListening
	}
	dir, err := SteamInstallPath()
	if err != nil {
		return err
	}
	session, err := currentSession()
	if err != nil {
		return err
	}
	for _, pid := range owners {
		path, err := processImage(pid)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return ErrCEFNotListening
		}
		if err != nil {
			return fmt.Errorf("无法核实 127.0.0.1:%d 的监听进程 PID %d：%w", port, pid, err)
		}
		var ownerSession uint32
		if err := windows.ProcessIdToSessionId(pid, &ownerSession); err != nil {
			if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
				return ErrCEFNotListening
			}
			return fmt.Errorf("无法核实 127.0.0.1:%d 的监听进程会话：%w", port, err)
		}
		if ownerSession != session || !isSteamWebHelper(dir, path) {
			return fmt.Errorf("127.0.0.1:%d 被 %s（PID %d）占用，请释放该端口后重试", port, filepath.Base(path), pid)
		}
	}
	return nil
}

func loopbackListeners(port uint16) ([]uint32, error) {
	const tcpTableOwnerPIDListener = 3
	var size uint32
	result, _, _ := getExtendedTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDListener, 0)
	if windows.Errno(result) != windows.ERROR_INSUFFICIENT_BUFFER || size < 4 {
		return nil, fmt.Errorf("读取 Windows TCP 监听表大小失败：%w", windows.Errno(result))
	}
	// 监听表可能在两次调用之间增长，按 API 返回的所需长度再读取一次
	for attempt := 0; attempt < 2; attempt++ {
		data := make([]byte, size)
		result, _, _ = getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDListener, 0)
		if result == 0 {
			return listenerPIDs(data, port), nil
		}
		if windows.Errno(result) != windows.ERROR_INSUFFICIENT_BUFFER {
			break
		}
	}
	return nil, fmt.Errorf("读取 Windows TCP 监听表失败：%w", windows.Errno(result))
}

func listenerPIDs(data []byte, port uint16) []uint32 {
	const rowSize = 24 // MIB_TCPROW_OWNER_PID 的六个 DWORD
	rows := int(binary.LittleEndian.Uint32(data[:4]))
	data = data[4:]
	var owners []uint32
	for i := 0; i < rows && len(data) >= rowSize; i++ {
		addr := binary.BigEndian.Uint32(data[4:8])
		if (addr == 0 || addr == 0x7f000001) && binary.BigEndian.Uint16(data[8:10]) == port {
			owners = append(owners, binary.LittleEndian.Uint32(data[20:24]))
		}
		data = data[rowSize:]
	}
	return owners
}
