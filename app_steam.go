package main

import (
	"context"
	"fmt"
	"time"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/packageverify"
	"steam-buff-extension-installer/internal/platform"
	"steam-buff-extension-installer/internal/release"
	"steam-buff-extension-installer/internal/steamflow"
)

func (a *App) steamRunner() *steamflow.Runner {
	return &steamflow.Runner{
		Platform:      platform.Native{},
		CEF:           steamflow.RealCEF{},
		FetchManifest: a.CheckRelease,
		EnsurePackage: func(ctx context.Context, entry model.ReleaseEntry) (string, error) {
			return a.ensurePackage(ctx, model.TargetChrome, entry)
		},
		InstallRegistry: func(ctx context.Context, entry model.ReleaseEntry, path string, prepare model.PrepareRegistration) error {
			return a.installRegistry(ctx, model.TargetChrome, entry, path, prepare)
		},
		RecordRegistration: func(registered steamflow.Registration) {
			a.mu.Lock()
			a.steamRegistration = &registered
			a.mu.Unlock()
		},
		VerifyRegistration: a.verifySteamRegistration,
		Sleep:              steamflow.Sleep,
	}
}

// CheckSteamVersion 只读检查，刷新页面时使用同一份清单，不覆盖安装或续检结果
func (a *App) CheckSteamVersion(ctx context.Context, manifest *model.ReleaseManifest) (model.SteamStatus, error) {
	runner := a.steamRunner()
	if manifest != nil {
		runner.FetchManifest = func(ctx context.Context) (model.ReleaseManifest, error) {
			if err := ctx.Err(); err != nil {
				return *manifest, err
			}
			if err := release.ValidateManifest(*manifest); err != nil {
				return *manifest, err
			}
			return *manifest, validateReleaseIDs(*manifest)
		}
	}
	status, decision, err := runner.CheckVersion(ctx, nil)
	// 已识别的损坏由确认页展示原始错误，并提供用户主动触发的修复
	if decision.Kind == steamflow.VersionDamaged {
		return status, nil
	}
	return status, err
}

func (a *App) InstallSteamAutomatically(ctx context.Context) (model.SteamStatus, error) {
	return a.installSteam(ctx, false)
}

// RepairSteamInstallation 由用户确认修复后调用，允许识别出的本地清单损坏进入安装流程
func (a *App) RepairSteamInstallation(ctx context.Context) (model.SteamStatus, error) {
	return a.installSteam(ctx, true)
}

func (a *App) installSteam(ctx context.Context, repair bool) (model.SteamStatus, error) {
	op, opCtx, err := a.beginOperation(ctx, "Steam 自动安装", "")
	if err != nil {
		return a.currentSteam(), err
	}
	defer a.endOperation(op)
	a.mu.Lock()
	a.steamRegistration = nil
	a.mu.Unlock()
	runner := a.steamRunner()
	if repair {
		return runner.Repair(opCtx, a.emitSteam)
	}
	return runner.Install(opCtx, a.emitSteam)
}

// ResumeSteamInstallation 对当前已注册的安装续检或按用户选择调试重启
func (a *App) ResumeSteamInstallation(ctx context.Context, restart bool) (model.SteamStatus, error) {
	op, opCtx, err := a.beginOperation(ctx, "续检 Steam 扩展", "")
	if err != nil {
		return a.currentSteam(), err
	}
	defer a.endOperation(op)
	a.mu.Lock()
	st, registered := a.steam, a.steamRegistration
	a.mu.Unlock()
	canResume := st.Stage == model.SteamMainWindowTimeout || st.Stage == model.SteamFailed && st.RetryKind == model.RetryResume
	canRestart := st.Stage == model.SteamMainWindowTimeout || st.CanRestart
	if registered == nil || !canResume || restart && !canRestart {
		return st, fmt.Errorf("当前没有可执行这项操作的 Steam 安装")
	}
	return a.steamRunner().Resume(opCtx, *registered, st, restart, a.emitSteam)
}

// GetSteamInstallStatus 仅返回自动安装的进度快照
func (a *App) GetSteamInstallStatus() model.SteamStatus { return a.currentSteam() }

func (a *App) verifySteamRegistration(ctx context.Context, registered steamflow.Registration) error {
	entry := registered.Entry
	path := registered.PackagePath
	if err := a.verifyRegistry(ctx, model.TargetChrome, entry.ExtensionID, model.RegistryEntry{Path: path, Version: entry.Version}); err != nil {
		return fmt.Errorf("无法复核 Steam Buff 注册项，请重新安装：%w", err)
	}
	if _, err := packageverify.VerifyFile(path, entry); err != nil {
		return fmt.Errorf("无法复核本次扩展包，请重新安装：%w", err)
	}
	return ctx.Err()
}

func (a *App) beginOperation(ctx context.Context, stage, id string) (*operation, context.Context, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shuttingDown {
		return nil, nil, fmt.Errorf("安装器正在关闭")
	}
	if a.operation != nil && a.operation.status.Running {
		return nil, nil, fmt.Errorf("已有安装任务正在运行")
	}
	opCtx, cancel := context.WithCancel(ctx)
	if id == "" {
		id = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	op := &operation{status: model.OperationStatus{ID: id, Running: true, Stage: stage}, cancel: cancel, done: make(chan struct{})}
	a.operation = op
	return op, opCtx, nil
}

func (a *App) endOperation(op *operation) {
	op.cancel()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation == op {
		a.operation.status.Running = false
	}
	close(op.done)
}

func (a *App) emitSteam(status model.SteamStatus) {
	a.mu.Lock()
	wasWaiting := a.steam.Stage == model.SteamWaitingForEnable
	waiting := status.Stage == model.SteamWaitingForEnable
	promptChanged := !a.shuttingDown && wasWaiting != waiting
	a.steam = status
	if status.Stage == model.SteamCompleted {
		a.steamRegistration = nil
	}
	a.mu.Unlock()
	if promptChanged && a.steamEnablePromptChanged != nil {
		a.steamEnablePromptChanged()
	}
}

func (a *App) currentSteam() model.SteamStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.steam
}
