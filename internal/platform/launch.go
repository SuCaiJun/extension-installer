package platform

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	steamImage          = "steam.exe"
	steamWebHelperImage = "steamwebhelper.exe"
	SteamExitTimeout    = 30 * time.Second
	steamExitPoll       = 250 * time.Millisecond
	steamWebHelperGrace = 2 * time.Second
)

// ErrCEFNotListening 表示本地调试端口尚未开始监听
var ErrCEFNotListening = errors.New("Steam CEF 端口尚未监听")

var errSteamReopened = errors.New("Steam 或网页助手在退出后重新出现，请退出 Steam 后重试")

type steamProcesses struct {
	mainRunning bool
	webHelpers  []uint32
}

type SteamLaunch struct {
	Exe  string
	Dir  string
	Args []string
}

func DebugLaunch(dir string) SteamLaunch {
	return SteamLaunch{
		Exe:  filepath.Join(dir, steamImage),
		Dir:  dir,
		Args: []string{"-dev", "-cef-enable-debugging"},
	}
}

func NormalLaunch(dir string) SteamLaunch {
	return SteamLaunch{Exe: filepath.Join(dir, steamImage), Dir: dir}
}

// CommandFor 设置工作目录并隐藏控制台窗口，不通过 cmd 拼接启动命令
func CommandFor(launch SteamLaunch) *exec.Cmd {
	cmd := exec.Command(launch.Exe, launch.Args...)
	cmd.Dir = launch.Dir
	configureHiddenWindow(cmd)
	return cmd
}

func SteamLaunchSpec(debug bool) (SteamLaunch, error) {
	dir, err := SteamInstallPath()
	if err != nil {
		return SteamLaunch{}, err
	}
	if debug {
		return DebugLaunch(dir), nil
	}
	return NormalLaunch(dir), nil
}

// StartSteam 直接启动 Steam.exe
// 注: 不绑定请求 Context，避免方法返回后把 Steam 进程杀掉
func StartSteam(debug bool) error {
	launch, err := SteamLaunchSpec(debug)
	if err != nil {
		return err
	}
	cmd := CommandFor(launch)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 Steam 失败：%w", err)
	}
	return cmd.Process.Release()
}

// CloseSteam 请求正常退出，并等待当前 Steam 安装的主进程和 WebHelper 都停止
func CloseSteam(ctx context.Context) error {
	dir, err := SteamInstallPath()
	if err != nil {
		return err
	}
	return closeSteam(ctx, dir)
}

func closeSteam(ctx context.Context, dir string) error {
	waitCtx, cancel := context.WithTimeout(ctx, SteamExitTimeout)
	defer cancel()
	state, err := inspectSteamProcesses(waitCtx, dir, false)
	if err != nil {
		return err
	}
	if state.mainRunning {
		if err := requestSteamShutdown(waitCtx, dir); err != nil {
			return err
		}
	}
	if err := waitSteamStopped(waitCtx, dir); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("等待 Steam 完全退出超时，请从 Steam 菜单退出并检查任务管理器：%w", err)
		}
		return err
	}
	return nil
}

func requestSteamShutdown(ctx context.Context, dir string) error {
	cmd := exec.CommandContext(ctx, filepath.Join(dir, steamImage), "-shutdown")
	cmd.Dir = dir
	configureHiddenWindow(cmd)
	// 不创建输出管道，避免 Steam 后代进程持有管道而卡住退出请求
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("请求 Steam 正常退出失败：%w", errors.Join(err, ctx.Err()))
	}
	return ctx.Err()
}

func waitSteamStopped(ctx context.Context, dir string) error {
	ticker := time.NewTicker(steamExitPoll)
	defer ticker.Stop()
	var helpersOnlySince time.Time
	cleaned := false
	for {
		state, err := inspectSteamProcesses(ctx, dir, true)
		if err != nil {
			return err
		}
		switch {
		case state.mainRunning && !helpersOnlySince.IsZero():
			return errSteamReopened
		case state.mainRunning:
			// 允许 Steam 自行关闭，这期间不处理网页助手
		case len(state.webHelpers) == 0:
			return ctx.Err()
		case helpersOnlySince.IsZero():
			helpersOnlySince = time.Now()
		case !cleaned && time.Since(helpersOnlySince) >= steamWebHelperGrace:
			if err := terminateSteamWebHelpers(ctx, dir, state.webHelpers); err != nil {
				return err
			}
			cleaned = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// CloseImage 只请求当前会话的浏览器窗口正常关闭，后台进程仍在时返回超时
func CloseImage(ctx context.Context, image string, timeout time.Duration) error {
	if image != "chrome.exe" && image != "msedge.exe" {
		return fmt.Errorf("不支持的浏览器进程")
	}
	if err := closeBrowserWindows(ctx, image); err != nil {
		return err
	}
	return WaitProcessStopped(ctx, image, timeout)
}

// ForceCloseImage 仅供正常退出超时且用户再次明确确认的目标使用
func ForceCloseImage(ctx context.Context, image string, timeout time.Duration) error {
	if image != "chrome.exe" && image != "msedge.exe" {
		return fmt.Errorf("不支持的浏览器进程")
	}
	running, err := ProcessRunning(ctx, image)
	if err != nil {
		return err
	}
	if !running {
		return nil
	}
	session, err := currentSession()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "taskkill", "/FI", fmt.Sprintf("SESSION eq %d", session), "/IM", image, "/F")
	if _, err := runCommand(ctx, cmd); err != nil {
		return fmt.Errorf("执行 taskkill 失败：%w", err)
	}
	return WaitProcessStopped(ctx, image, timeout)
}

type Native struct{}

func (Native) SteamInstallPath() (string, error) { return SteamInstallPath() }

func (Native) ProcessRunning(ctx context.Context, image string) (bool, error) {
	if image == steamImage {
		dir, err := SteamInstallPath()
		if err != nil {
			return false, err
		}
		state, err := inspectSteamProcesses(ctx, dir, false)
		return state.mainRunning, err
	}
	return ProcessRunning(ctx, image)
}

func (Native) CloseSteam(ctx context.Context) error { return CloseSteam(ctx) }

// CheckSteamStopped 在写入配置前复核退出状态，期间重新启动则交给用户决定是否重试
func (Native) CheckSteamStopped(ctx context.Context, dir string) error {
	state, err := inspectSteamProcesses(ctx, dir, true)
	if err != nil {
		return err
	}
	if state.mainRunning || len(state.webHelpers) != 0 {
		return errSteamReopened
	}
	return nil
}

func (Native) WaitProcessStopped(ctx context.Context, image string, timeout time.Duration) error {
	return WaitProcessStopped(ctx, image, timeout)
}

func (Native) StartSteam(debug bool) error { return StartSteam(debug) }
