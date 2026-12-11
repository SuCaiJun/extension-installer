package steamflow

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/platform"
	steamcdp "steam-buff-extension-installer/internal/steam"
)

const (
	ChromeExtensionID    = model.ChromeExtensionID
	EnablePollInterval   = 2 * time.Second
	EnablePollTimeout    = 10 * time.Minute // 留给用户在扩展页打开开关
	CEFReadyTimeout      = 300 * time.Second
	MainWindowTimeout    = 300 * time.Second // 登录期间等待用户操作，超时后由用户选择
	ExtensionsAPITimeout = 20 * time.Second
	MainWindowSettle     = 3 * time.Second
	steamImage           = "steam.exe"
)

// ErrMainWindowTimeout 表示登录页或启动过程中一直没等到 Steam 主窗口
var ErrMainWindowTimeout = errors.New("等待 Steam 主窗口超时")

type Platform interface {
	SteamInstallPath() (string, error)
	ProcessRunning(ctx context.Context, image string) (bool, error)
	CloseSteam(ctx context.Context) error
	CheckSteamStopped(ctx context.Context, dir string) error
	StartSteam(debug bool) error
}

type CEF interface {
	CheckPort(ctx context.Context) error
	ListTargets(ctx context.Context) ([]steamcdp.Target, error)
	WaitReady(ctx context.Context, timeout time.Duration) error
	OpenExtensionsPage(ctx context.Context) (steamcdp.Target, error)
	ReadExtensionState(ctx context.Context, target steamcdp.Target, extensionID string) (steamcdp.ExtensionState, error)
	WaitExtensionsAPI(ctx context.Context, target steamcdp.Target, timeout time.Duration, onConnected func()) error
}

type Runner struct {
	Platform                Platform
	CEF                     CEF
	FetchManifest           func(ctx context.Context) (model.ReleaseManifest, error)
	EnsurePackage           func(ctx context.Context, entry model.ReleaseEntry) (string, error)
	InstallRegistry         func(ctx context.Context, entry model.ReleaseEntry, path string, prepare model.PrepareRegistration) error
	RecordRegistration      func(Registration)
	VerifyRegistration      func(context.Context, Registration) error
	ReadLocalVersion        func() (steamcdp.ExtensionState, error)
	HasExternalUninstall    func(extensionID string) (bool, error)
	RemoveExternalUninstall func(extensionID string) (func() error, error)
	Sleep                   func(ctx context.Context, d time.Duration) error
	EnablePollInterval      time.Duration
	EnablePollTimeout       time.Duration
	CEFReadyTimeout         time.Duration
	MainWindowTimeout       time.Duration
	MainWindowSettle        time.Duration
	ExtensionsAPITimeout    time.Duration
}

// Registration 保留本次已验证的 Steam 安装位置、外部注册项及其 CRX 清单
type Registration struct {
	SteamPath   string
	PackagePath string
	Entry       model.ReleaseEntry
}

func Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *Runner) CheckVersion(ctx context.Context, emit func(model.SteamStatus)) (model.SteamStatus, VersionDecision, error) {
	status, decision, _, err := r.checkVersion(ctx, emit, false)
	return status, decision, err
}

func (r *Runner) checkVersion(ctx context.Context, emit func(model.SteamStatus), repair bool) (model.SteamStatus, VersionDecision, model.ReleaseEntry, error) {
	st := r.status(model.SteamCheckingVersion, "正在检查扩展版本信息...")
	st.RetryKind = model.RetryRecheck
	r.emit(emit, st)

	path, err := r.Platform.SteamInstallPath()
	if err != nil {
		failed, failErr := r.fail(emit, st, err, model.RetryRecheck)
		return failed, VersionDecision{}, model.ReleaseEntry{}, failErr
	}
	st.InstallPath = path

	local, localErr := r.localVersion()
	if localErr != nil && !errors.Is(localErr, steamcdp.ErrLocalManifestDamaged) {
		failed, failErr := r.fail(emit, st, localErr, model.RetryRecheck)
		return failed, VersionDecision{}, model.ReleaseEntry{}, failErr
	}
	if local.Found {
		st.Version = local.Version
		st.ExtensionID = local.ID
	}

	manifest, err := r.FetchManifest(ctx)
	if err != nil {
		failed, failErr := r.fail(emit, st, errors.Join(localErr, err), model.RetryRecheck)
		return failed, VersionDecision{}, model.ReleaseEntry{}, failErr
	}
	cloud := manifest.Latest[model.TargetChrome]
	st.CloudVersion = cloud.Version
	st.ExtensionID = ChromeExtensionID

	decision, classifyErr := ClassifyVersion(local, cloud)
	if localErr != nil && classifyErr == nil {
		decision.Kind = VersionDamaged
	}
	classifyErr = errors.Join(localErr, classifyErr)
	if classifyErr != nil {
		if repair && decision.Kind == VersionDamaged {
			return st, decision, cloud, nil
		}
		failed, failErr := r.fail(emit, st, classifyErr, retryKindFor(decision.Kind))
		return failed, decision, cloud, failErr
	}
	st.Stage = decision.Stage
	st.Message = decision.Message
	st.Error = ""
	st.RetryKind = ""
	st.Progress = ProgressFor(st.Stage)
	r.emit(emit, st)
	return st, decision, cloud, nil
}

// 进页检查只读 htmlcache 清单，不启动 Steam，也不打开扩展管理页
func (r *Runner) localVersion() (steamcdp.ExtensionState, error) {
	if r.ReadLocalVersion != nil {
		return r.ReadLocalVersion()
	}
	root, err := steamcdp.DefaultHTMLCacheRoot()
	if err != nil {
		return steamcdp.ExtensionState{}, err
	}
	return steamcdp.ReadLocalExtensionVersion(root, ChromeExtensionID)
}

func (r *Runner) Install(ctx context.Context, emit func(model.SteamStatus)) (model.SteamStatus, error) {
	return r.install(ctx, emit, false)
}

// Repair 允许用户确认过的清单损坏走同一条下载校验和注册路径
func (r *Runner) Repair(ctx context.Context, emit func(model.SteamStatus)) (model.SteamStatus, error) {
	return r.install(ctx, emit, true)
}

func (r *Runner) install(ctx context.Context, emit func(model.SteamStatus), repair bool) (model.SteamStatus, error) {
	st, _, entry, err := r.checkVersion(ctx, emit, repair)
	if err != nil {
		return st, err
	}
	retry := model.RetryInstall
	if repair {
		retry = model.RetryRepair
	}
	st.RetryKind = ""
	st = r.setStage(st, model.SteamDownloading, "正在下载并校验扩展包...")
	r.emit(emit, st)
	path, err := r.EnsurePackage(ctx, entry)
	if err != nil {
		return r.fail(emit, st, err, retry)
	}
	if err := ctx.Err(); err != nil {
		return r.fail(emit, st, err, retry)
	}

	st = r.setStage(st, model.SteamCheckingCEFPort, "正在检查 Steam 调试端口...")
	r.emit(emit, st)
	if err := r.checkPortBeforeClosing(ctx); err != nil {
		return r.fail(emit, st, err, retry)
	}

	st = r.setStage(st, model.SteamClosing, "正在等待 Steam 退出...")
	r.emit(emit, st)
	running, err := r.Platform.ProcessRunning(ctx, steamImage)
	if err != nil {
		return r.fail(emit, st, err, retry)
	}
	st.Running, st.RunningKnown = running, true
	// 主进程已退出时也要等待 WebHelper，之后才能修改 Preferences
	if err := r.Platform.CloseSteam(ctx); err != nil {
		return r.fail(emit, st, err, retry)
	}
	if running {
		st.ClosedSteam = true
	}
	st.Running = false
	if err := ctx.Err(); err != nil {
		return r.fail(emit, st, err, retry)
	}

	st = r.setStage(st, model.SteamInstalling, "正在检查扩展卸载记录...")
	r.emit(emit, st)
	prepare := func(ctx context.Context) (func() error, error) {
		// 注册锁可能等待其他安装实例。在事务内复核后才能写 Steam Preferences
		if err := r.Platform.CheckSteamStopped(ctx, st.InstallPath); err != nil {
			return nil, err
		}
		restore, err := r.clearBlockedExternalInstallIfPresent(emit, &st, entry.ExtensionID)
		if err == nil {
			st = r.setStage(st, model.SteamInstalling, "正在安装至 Steam...")
			r.emit(emit, st)
		}
		return restore, err
	}
	if err := r.InstallRegistry(ctx, entry, path, prepare); err != nil {
		return r.fail(emit, st, err, retry)
	}
	if r.RecordRegistration != nil {
		r.RecordRegistration(Registration{SteamPath: st.InstallPath, PackagePath: path, Entry: entry})
	}
	st.Version = entry.Version
	st.ExtensionID = entry.ExtensionID
	st.CloudVersion = entry.Version
	st = r.setStage(st, model.SteamInstalled, "已注册 Steam Buff")
	r.emit(emit, st)
	return r.confirmInstallation(ctx, st, false, true, emit)
}

// Resume 只复核本次注册并续检，包或注册项发生变化时由用户决定是否重新安装
func (r *Runner) Resume(ctx context.Context, registered Registration, st model.SteamStatus, restart bool, emit func(model.SteamStatus)) (model.SteamStatus, error) {
	allowLaunch := st.Stage != model.SteamMainWindowTimeout
	st.RetryKind = ""
	st.TargetID = ""
	st.DeveloperMode = nil
	st.Enabled = nil
	st.CEFConnected = false
	st.CEFState = ""
	st.CanRestart = restart && (st.CanRestart || st.Stage == model.SteamMainWindowTimeout)
	st = r.setStage(st, model.SteamInstalled, "正在复核已注册的 Steam Buff...")
	r.emit(emit, st)
	if err := ctx.Err(); err != nil {
		return r.fail(emit, st, err, model.RetryResume)
	}
	dir, err := r.Platform.SteamInstallPath()
	if err != nil {
		return r.fail(emit, st, err, model.RetryInstall)
	}
	if !strings.EqualFold(filepath.Clean(dir), filepath.Clean(registered.SteamPath)) {
		return r.fail(emit, st, fmt.Errorf("Steam 安装目录已变化，请重新安装"), model.RetryInstall)
	}
	if err := r.VerifyRegistration(ctx, registered); err != nil {
		return r.fail(emit, st, err, model.RetryInstall)
	}
	return r.confirmInstallation(ctx, st, restart, allowLaunch, emit)
}

func (r *Runner) confirmInstallation(ctx context.Context, st model.SteamStatus, restart, allowLaunch bool, emit func(model.SteamStatus)) (model.SteamStatus, error) {
	if restart {
		if err := r.restartDebugSteam(ctx, &st, emit); err != nil {
			return r.fail(emit, st, err, model.RetryResume)
		}
	} else if err := r.ensureDebugCEF(ctx, &st, allowLaunch, emit); err != nil {
		return r.fail(emit, st, err, model.RetryResume)
	}

	st = r.setStage(st, model.SteamWaitingMainWindow, "正在等待 Steam 主窗口，请在 Steam 中完成登录")
	r.emit(emit, st)
	target, err := r.waitExtensionsHost(ctx)
	if err != nil {
		if !errors.Is(err, ErrMainWindowTimeout) {
			if steamcdp.CEFStarting(err) && ctx.Err() == nil {
				st = r.setStage(st, model.SteamWaitingCEF, "Steam 调试连接中断")
				err = r.reportCEFUnavailable(ctx, &st, err)
			}
			return r.fail(emit, st, err, model.RetryResume)
		}
		st = r.setStage(st, model.SteamMainWindowTimeout, "仍在等待 Steam 主窗口")
		st.RetryKind = model.RetryResume
		st.Error = err.Error()
		r.emit(emit, st)
		return st, nil
	}
	if target.ID == "" {
		if err := r.sleep(ctx, r.mainWindowSettle()); err != nil {
			return r.fail(emit, st, err, model.RetryResume)
		}
		st = r.setStage(st, model.SteamOpeningExtensions, "正在打开 Steam 扩展管理页...")
		r.emit(emit, st)
		target, err = r.ensureExtensionsTarget(ctx)
		if err != nil {
			return r.fail(emit, st, err, model.RetryResume)
		}
	} else {
		st = r.setStage(st, model.SteamOpeningExtensions, "正在连接已打开的 Steam 扩展管理页...")
	}
	if err := r.checkExtensionsTarget(ctx, target, &st, emit); err != nil {
		return r.fail(emit, st, err, model.RetryResume)
	}
	st = r.setStage(st, model.SteamWaitingExtension, "正在等待 Steam 载入扩展...")
	r.emit(emit, st)
	if err := r.waitEnabled(ctx, target, st.Version, &st, emit); err != nil {
		return r.fail(emit, st, err, model.RetryResume)
	}
	st = r.setStage(st, model.SteamCompleted, "安装成功")
	r.emit(emit, st)
	return st, nil
}

func (r *Runner) ensureDebugCEF(ctx context.Context, st *model.SteamStatus, allowLaunch bool, emit func(model.SteamStatus)) error {
	*st = r.setStage(*st, model.SteamWaitingCEF, "正在连接 Steam CEF...")
	r.emit(emit, *st)
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline := time.Now().Add(r.cefReadyTimeout())
	probeCtx, cancel := context.WithDeadline(ctx, deadline)
	targets, err := r.CEF.ListTargets(probeCtx)
	probeErr := probeCtx.Err()
	cancel()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if probeErr != nil {
		return r.reportCEFUnavailable(ctx, st, errors.Join(err, probeErr))
	}
	if err == nil && steamcdp.HasDebuggableTarget(targets) {
		st.CEFState = model.CEFTargets
		r.emit(emit, *st)
		return nil
	}
	if err == nil {
		st.CEFState = model.CEFTargets
	} else if errors.Is(err, platform.ErrCEFNotListening) {
		st.CEFState = model.CEFNotListening
	}
	if err != nil && !steamcdp.CEFStarting(err) {
		return err
	}
	if !allowLaunch {
		return r.waitDebugCEF(ctx, st, deadline, emit)
	}
	running, err := r.Platform.ProcessRunning(ctx, steamImage)
	if err != nil {
		return err
	}
	st.Running, st.RunningKnown = running, true
	if running {
		return r.waitDebugCEF(ctx, st, deadline, emit)
	}
	return r.startDebugSteam(ctx, st, deadline, emit)
}

func (r *Runner) startDebugSteam(ctx context.Context, st *model.SteamStatus, deadline time.Time, emit func(model.SteamStatus)) error {
	*st = r.setStage(*st, model.SteamLaunchingDebug, "正在启动 Steam...")
	r.emit(emit, *st)
	if err := ctx.Err(); err != nil {
		return err
	}
	if time.Until(deadline) <= 0 {
		return r.reportCEFUnavailable(ctx, st, context.DeadlineExceeded)
	}
	if err := r.Platform.StartSteam(true); err != nil {
		return err
	}
	st.StartedDebug = true
	st.RunningKnown = false
	return r.waitDebugCEF(ctx, st, deadline, emit)
}

func (r *Runner) waitDebugCEF(ctx context.Context, st *model.SteamStatus, deadline time.Time, emit func(model.SteamStatus)) error {
	*st = r.setStage(*st, model.SteamWaitingCEF, "正在连接 Steam CEF...")
	r.emit(emit, *st)
	if err := ctx.Err(); err != nil {
		return err
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return r.reportCEFUnavailable(ctx, st, context.DeadlineExceeded)
	}
	if err := r.CEF.WaitReady(ctx, remaining); err != nil {
		return r.reportCEFUnavailable(ctx, st, err)
	}
	st.CEFState = model.CEFTargets
	r.emit(emit, *st)
	return nil
}

func (r *Runner) reportCEFUnavailable(ctx context.Context, st *model.SteamStatus, cause error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	running, queryErr := r.Platform.ProcessRunning(ctx, steamImage)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if queryErr != nil {
		st.RunningKnown = false
		return fmt.Errorf("Steam CEF 未就绪（http://%s/json/list），无法读取 Steam 进程状态：%w", steamcdp.DebugAddress, errors.Join(cause, queryErr))
	}
	st.Running, st.RunningKnown = running, true
	if errors.Is(cause, context.DeadlineExceeded) {
		portErr := r.CEF.CheckPort(ctx)
		switch {
		case errors.Is(portErr, platform.ErrCEFNotListening):
			st.CEFState = model.CEFNotListening
			st.CanRestart = running
		case portErr != nil:
			st.CEFState = ""
			cause = errors.Join(cause, portErr)
		case st.CEFState != model.CEFTargets:
			st.CEFState = model.CEFListening
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return fmt.Errorf("Steam CEF 未就绪（http://%s/json/list，Steam 运行=%t）：%w", steamcdp.DebugAddress, running, cause)
}

func (r *Runner) checkPortBeforeClosing(ctx context.Context) error {
	err := r.CEF.CheckPort(ctx)
	if errors.Is(err, platform.ErrCEFNotListening) {
		return nil
	}
	return err
}

func (r *Runner) restartDebugSteam(ctx context.Context, st *model.SteamStatus, emit func(model.SteamStatus)) error {
	*st = r.setStage(*st, model.SteamRestarting, "正在重启 Steam...")
	r.emit(emit, *st)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.checkPortBeforeClosing(ctx); err != nil {
		return err
	}
	if err := r.Platform.CloseSteam(ctx); err != nil {
		return err
	}
	st.ClosedSteam = st.ClosedSteam || st.Running
	st.Running, st.RunningKnown = false, true
	st.CEFConnected = false
	st.CEFState = ""
	st.CanRestart = false
	return r.ensureDebugCEF(ctx, st, true, emit)
}

// ensureExtensionsTarget 在实际打开新页之前复核用户是否已经手动打开
func (r *Runner) ensureExtensionsTarget(ctx context.Context) (steamcdp.Target, error) {
	targets, err := r.CEF.ListTargets(ctx)
	if err != nil {
		return steamcdp.Target{}, err
	}
	if target, ok := steamcdp.FindExtensionsPage(targets); ok {
		return target, nil
	}
	return r.CEF.OpenExtensionsPage(ctx)
}

func (r *Runner) checkExtensionsTarget(ctx context.Context, target steamcdp.Target, st *model.SteamStatus, emit func(model.SteamStatus)) error {
	st.TargetID = target.ID
	st.CEFState = model.CEFTargets
	st.CEFConnected = false
	r.emit(emit, *st)
	if err := r.CEF.WaitExtensionsAPI(ctx, target, r.extensionsAPITimeout(), func() {
		st.CEFConnected = true
		st.CEFState = model.CEFWebSocket
		r.emit(emit, *st)
	}); err != nil {
		return err
	}
	st.CEFState = model.CEFManagement
	r.emit(emit, *st)
	return nil
}

// 已打开的管理页可以直接检查。只有需要新开管理页才等待主窗口
func (r *Runner) waitExtensionsHost(ctx context.Context) (steamcdp.Target, error) {
	waitCtx, cancel := context.WithTimeout(ctx, r.mainWindowTimeout())
	defer cancel()
	var lastProbeErr error
	for waitCtx.Err() == nil {
		targets, err := r.CEF.ListTargets(waitCtx)
		switch {
		case waitCtx.Err() != nil:
			if err != nil {
				lastProbeErr = err
			}
			continue
		case err != nil && !steamcdp.CEFStarting(err):
			return steamcdp.Target{}, err
		case err != nil:
			lastProbeErr = err
		default:
			lastProbeErr = nil
			if target, ok := steamcdp.FindExtensionsPage(targets); ok {
				return target, nil
			}
			if _, ok := steamcdp.FindMainWindow(targets); ok {
				return steamcdp.Target{}, nil
			}
		}
		if err := r.sleep(waitCtx, 500*time.Millisecond); err != nil && waitCtx.Err() == nil {
			return steamcdp.Target{}, err
		}
	}
	if ctx.Err() != nil {
		return steamcdp.Target{}, ctx.Err()
	}
	if lastProbeErr != nil {
		return steamcdp.Target{}, errors.Join(lastProbeErr, waitCtx.Err())
	}
	return steamcdp.Target{}, ErrMainWindowTimeout
}

func (r *Runner) waitEnabled(ctx context.Context, target steamcdp.Target, wantVersion string, st *model.SteamStatus, emit func(model.SteamStatus)) (err error) {
	waitCtx, cancel := context.WithTimeout(ctx, r.enablePollTimeout())
	defer cancel()
	defer func() {
		if err == nil {
			return
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if waitCtx.Err() == context.DeadlineExceeded {
			if st.Stage == model.SteamWaitingForEnable {
				err = fmt.Errorf("等待启用 Steam Buff 超时：%w", err)
			} else {
				err = fmt.Errorf("等待 Steam 载入扩展超时（%s）：%w", st.Message, err)
			}
		}
	}()
	for {
		state, err := r.CEF.ReadExtensionState(waitCtx, target, ChromeExtensionID)
		if err != nil {
			return err
		}
		if state.Found && state.ID != ChromeExtensionID {
			return fmt.Errorf("读取到的扩展 ID 与本次安装不一致")
		}
		stage := model.SteamWaitingExtension
		message := "正在等待 Steam 载入扩展..."
		if state.Found && state.Version != wantVersion {
			message = fmt.Sprintf("正在等待 Steam 载入版本 %s（当前 %s）", wantVersion, state.Version)
		}
		if state.Found && state.Version == wantVersion {
			stage = model.SteamWaitingForEnable
			message = "请在 Steam 扩展管理页启用 Steam Buff"
			st.Version = state.Version
			st.ExtensionID = state.ID
			enabled := state.Enabled
			st.Enabled = &enabled
			if enabled {
				return nil
			}
		} else {
			st.Enabled = nil
		}
		if st.Stage != stage || st.Message != message || st.TargetID != target.ID {
			*st = r.setStage(*st, stage, message)
			st.TargetID = target.ID
			r.emit(emit, *st)
		}
		if err := r.sleep(waitCtx, r.enablePollInterval()); err != nil {
			return err
		}
		// 保留已打开的管理页；仅在用户关闭或替换目标时重新取得页面
		targets, err := r.CEF.ListTargets(waitCtx)
		if err != nil {
			return err
		}
		next, ok := steamcdp.FindExtensionsPage(targets)
		if !ok {
			next, err = r.CEF.OpenExtensionsPage(waitCtx)
			if err != nil {
				return err
			}
		}
		if next.ID != target.ID || next.WebSocketDebuggerURL != target.WebSocketDebuggerURL {
			st.Enabled = nil
			if err := r.checkExtensionsTarget(waitCtx, next, st, emit); err != nil {
				return err
			}
		}
		target = next
	}
}

func (r *Runner) status(stage model.SteamStage, message string) model.SteamStatus {
	return model.SteamStatus{Stage: stage, Message: message, Progress: ProgressFor(stage)}
}

func (r *Runner) setStage(st model.SteamStatus, stage model.SteamStage, message string) model.SteamStatus {
	st.Stage = stage
	st.Message = message
	st.Error = ""
	st.FailedStage = ""
	st.Progress = ProgressFor(stage)
	return st
}

func (r *Runner) fail(emit func(model.SteamStatus), st model.SteamStatus, err error, retryKind string) (model.SteamStatus, error) {
	if st.Stage != model.SteamFailed {
		st.FailedStage = st.Stage
	}
	st.Stage = model.SteamFailed
	st.Error = err.Error()
	st.Message = err.Error()
	st.RetryKind = retryKind
	r.emit(emit, st)
	return st, err
}

func (r *Runner) emit(emit func(model.SteamStatus), st model.SteamStatus) {
	if emit != nil {
		emit(st)
	}
}

func (r *Runner) sleep(ctx context.Context, d time.Duration) error {
	if r.Sleep != nil {
		return r.Sleep(ctx, d)
	}
	return Sleep(ctx, d)
}

func (r *Runner) enablePollInterval() time.Duration {
	if r.EnablePollInterval > 0 {
		return r.EnablePollInterval
	}
	return EnablePollInterval
}

func (r *Runner) enablePollTimeout() time.Duration {
	if r.EnablePollTimeout > 0 {
		return r.EnablePollTimeout
	}
	return EnablePollTimeout
}

func (r *Runner) cefReadyTimeout() time.Duration {
	if r.CEFReadyTimeout > 0 {
		return r.CEFReadyTimeout
	}
	return CEFReadyTimeout
}

func (r *Runner) mainWindowTimeout() time.Duration {
	if r.MainWindowTimeout > 0 {
		return r.MainWindowTimeout
	}
	return MainWindowTimeout
}

func (r *Runner) mainWindowSettle() time.Duration {
	if r.MainWindowSettle > 0 {
		return r.MainWindowSettle
	}
	return MainWindowSettle
}

func (r *Runner) hasBlockedExternalInstall(extensionID string) (bool, error) {
	if r.HasExternalUninstall != nil {
		return r.HasExternalUninstall(extensionID)
	}
	root, err := steamcdp.DefaultHTMLCacheRoot()
	if err != nil {
		return false, err
	}
	return steamcdp.HasExternalUninstall(root, extensionID)
}

func (r *Runner) removeBlockedExternalInstall(extensionID string) (func() error, error) {
	if r.RemoveExternalUninstall != nil {
		return r.RemoveExternalUninstall(extensionID)
	}
	root, err := steamcdp.DefaultHTMLCacheRoot()
	if err != nil {
		return nil, err
	}
	return steamcdp.RemoveExternalUninstall(root, extensionID)
}

// clearBlockedExternalInstallIfPresent 在注册事务中处理本次卸载记录
func (r *Runner) clearBlockedExternalInstallIfPresent(emit func(model.SteamStatus), st *model.SteamStatus, extensionID string) (func() error, error) {
	has, err := r.hasBlockedExternalInstall(extensionID)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, nil
	}
	*st = r.setStage(*st, model.SteamInstalling, "正在清理扩展卸载记录...")
	r.emit(emit, *st)
	return r.removeBlockedExternalInstall(extensionID)
}

func (r *Runner) extensionsAPITimeout() time.Duration {
	if r.ExtensionsAPITimeout > 0 {
		return r.ExtensionsAPITimeout
	}
	return ExtensionsAPITimeout
}

func retryKindFor(kind VersionKind) string {
	if kind == VersionDamaged {
		return model.RetryRepair
	}
	return model.RetryRecheck
}
