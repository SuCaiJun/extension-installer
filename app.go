package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"steam-buff-extension-installer/internal/browserflow"
	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/packageverify"
	"steam-buff-extension-installer/internal/registry"
	"steam-buff-extension-installer/internal/release"
	"steam-buff-extension-installer/internal/steamflow"
	"steam-buff-extension-installer/internal/storage"
)

const (
	chromeExtensionID = model.ChromeExtensionID
	edgeExtensionID   = model.EdgeExtensionID
)

type App struct {
	mu                       sync.Mutex
	releases                 *release.Client
	registry                 model.Registry
	operation                *operation
	shuttingDown             bool
	steam                    model.SteamStatus
	steamRegistration        *steamflow.Registration
	steamEnablePromptChanged func()
}

type operation struct {
	profiles map[model.Target]string
	status   model.OperationStatus
	cancel   context.CancelFunc
	done     chan struct{}
}

func NewApp() (*App, error) {
	client, err := release.NewClient(release.DefaultBaseURL, release.NewHTTPClient())
	if err != nil {
		return nil, err
	}
	return &App{releases: client, registry: registry.NewWindows(), steam: model.SteamStatus{Stage: model.SteamIdle}}, nil
}

// CheckRelease loads and validates the single release manifest used by the app
func (a *App) CheckRelease(ctx context.Context) (model.ReleaseManifest, error) {
	manifest, err := a.releases.FetchManifest(ctx)
	if err != nil {
		return manifest, err
	}
	return manifest, validateReleaseIDs(manifest)
}

func validateReleaseIDs(manifest model.ReleaseManifest) error {
	if manifest.Latest[model.TargetChrome].ExtensionID != chromeExtensionID {
		return fmt.Errorf("Chrome 扩展 ID 与已确认目标不一致")
	}
	if manifest.Latest[model.TargetEdge].ExtensionID != edgeExtensionID {
		return fmt.Errorf("Edge 扩展 ID 与已确认目标不一致")
	}
	return nil
}

// GetStatus 返回完整的兼容快照，向导分别按需读取发布、浏览器和安装器更新信息
func (a *App) GetStatus(ctx context.Context) (model.StatusSnapshot, error) {
	manifest, err := a.CheckRelease(ctx)
	if err != nil {
		return model.StatusSnapshot{}, err
	}
	hosts := a.browserStatus(ctx, manifest, true, nil)
	snapshot, err := a.CheckInstallerUpdate(ctx)
	snapshot.Manifest = &manifest
	snapshot.Hosts = hosts
	snapshot.Steam = a.currentSteam()
	return snapshot, err
}

// CheckInstallerUpdate 独立读取安装器自身的更新信息
func (a *App) CheckInstallerUpdate(ctx context.Context) (model.StatusSnapshot, error) {
	snapshot := model.StatusSnapshot{AppVersion: Version}
	installer, err := a.releases.FetchInstaller(ctx)
	if err != nil {
		snapshot.AppUpdateError = err.Error()
	} else {
		snapshot.LatestAppVersion = installer.Version
		snapshot.AppUpdateURL = installer.Download
		snapshot.AppUpdateAvailable = installerUpdateAvailable(installer.Version)
	}
	return snapshot, ctx.Err()
}

// GetBrowserRegistrationStatus 为首页读取注册记录、包文件和版本
func (a *App) GetBrowserRegistrationStatus(ctx context.Context, manifest model.ReleaseManifest) ([]model.HostStatus, error) {
	return a.getBrowserStatus(ctx, manifest, false, nil)
}

// GetBrowserStatus 读取浏览器实际安装状态、重装预检和登记来源
func (a *App) GetBrowserStatus(ctx context.Context, manifest model.ReleaseManifest) ([]model.HostStatus, error) {
	return a.getBrowserStatus(ctx, manifest, true, nil)
}

// GetBrowserStatusForProfiles 使用安装时确定的配置复核本次结果
func (a *App) GetBrowserStatusForProfiles(ctx context.Context, manifest model.ReleaseManifest, profiles map[model.Target]string) ([]model.HostStatus, error) {
	return a.getBrowserStatus(ctx, manifest, true, profiles)
}

func (a *App) getBrowserStatus(ctx context.Context, manifest model.ReleaseManifest, inspectProfiles bool, profiles map[model.Target]string) ([]model.HostStatus, error) {
	if err := release.ValidateManifest(manifest); err != nil {
		return nil, err
	}
	if err := validateReleaseIDs(manifest); err != nil {
		return nil, err
	}
	return a.browserStatus(ctx, manifest, inspectProfiles, profiles), ctx.Err()
}

func (a *App) browserStatus(ctx context.Context, manifest model.ReleaseManifest, inspectProfiles bool, profiles map[model.Target]string) []model.HostStatus {
	hosts := make([]model.HostStatus, 0, 2)
	deps := browserflow.NativeDeps()
	for _, target := range []model.Target{model.TargetChrome, model.TargetEdge} {
		entry := manifest.Latest[target]
		status := model.HostStatus{Target: target, State: "未注册", StateCode: model.HostUnregistered}
		var processErr, prefsErr error
		if inspectProfiles {
			var root string
			var err error
			if profile := profiles[target]; profile != "" {
				root, err = browserflow.ProfileRoot(target, profile)
			} else {
				root, err = deps.PrefsRoot(target)
			}
			prefsErr = err
			extension := model.BrowserExtensionStatus{StateCode: model.BrowserUnknown}
			if prefsErr == nil {
				extension, err = browserflow.ReadExtensionStatusInProfile(root, entry.ExtensionID)
				status.UninstallBlocked, prefsErr = deps.HasUninstall(root, entry.ExtensionID)
			}
			if err != nil {
				extension.StateCode = model.BrowserCheckFailed
				extension.Message = err.Error()
			}
			status.Extension = &extension
			status.Running, processErr = deps.ProcessRunning(ctx, browserflow.ProcessImage(target))
			registration, registrationErr := a.registrationInfo(ctx, target, entry)
			if registrationErr != nil {
				registration = &model.BrowserRegistrationStatus{Message: registrationErr.Error()}
			}
			status.Registration = registration
		}
		registered, ok, readErr := a.registry.Read(ctx, target, entry.ExtensionID)
		if readErr == nil && ok {
			status.Registered = true
			status.Version = registered.Version
			status.NeedsRestart = status.Running
			if registered.UpdateURLOnly || registered.HasUpdateURL {
				status.Version = ""
				status.State = "已登记更新地址"
				status.StateCode = model.HostUpdateURL
			} else {
				status.State = "已注册，待浏览器确认"
				status.StateCode = model.HostRegistered
				status.VersionComparison, readErr = checkRegistration(registered, entry)
			}
		}
		if err := errors.Join(readErr, processErr, prefsErr); err != nil {
			status.State = "检测失败"
			status.StateCode = model.HostCheckFailed
			status.Message = err.Error()
		}
		if extension := status.Extension; extension != nil {
			registered := status.Registered || status.Registration != nil && status.Registration.Source != ""
			if err := browserflow.DescribeInstallation(extension, registered, entry.Version); err != nil {
				extension.StateCode, extension.Message = model.BrowserCheckFailed, err.Error()
			}
		}
		hosts = append(hosts, status)
	}
	return hosts
}

// 注册状态只核对记录、文件存在和版本，实际安装与续检负责完整验包
func checkRegistration(registered model.RegistryEntry, entry model.ReleaseEntry) (*int, error) {
	if registered.Path == "" || registered.Version == "" {
		return nil, fmt.Errorf("注册表记录不完整")
	}
	info, err := os.Stat(registered.Path)
	if err != nil {
		return nil, fmt.Errorf("无法读取注册表指定的扩展包：%w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("注册表指定的扩展包不是常规文件")
	}
	comparison, err := release.CompareVersions(registered.Version, entry.Version)
	if err != nil {
		return nil, err
	}
	return &comparison, nil
}

// InstallOrUpdate runs one validated package transaction for the requested targets
func (a *App) InstallOrUpdate(ctx context.Context, req model.InstallRequest) (model.OperationStatus, error) {
	if len(req.Targets) == 0 {
		return model.OperationStatus{}, fmt.Errorf("至少选择一个安装目标")
	}
	op, operationCtx, err := a.beginWithConsent(ctx, "读取发布清单", req.OperationID, &req)
	if err != nil {
		return model.OperationStatus{}, err
	}
	defer a.endOperation(op)

	targets := uniqueTargets(req.Targets)
	for _, target := range targets {
		if !target.Valid() {
			return a.finishOperation(op, fmt.Errorf("不支持的安装目标：%q", target))
		}
	}
	manifest, err := a.CheckRelease(operationCtx)
	if err != nil {
		return a.finishOperation(op, err)
	}
	a.setOperation(op, "准备下载", 0)

	needChrome := containsTarget(targets, model.TargetChrome) || containsTarget(targets, model.TargetSteam)
	paths := make(map[model.Target]string)
	entries := make(map[model.Target]model.ReleaseEntry)
	packageErrors := make(map[model.Target]error)
	if needChrome {
		path, err := a.ensurePackage(operationCtx, model.TargetChrome, manifest.Latest[model.TargetChrome])
		if err != nil {
			packageErrors[model.TargetChrome] = err
		} else {
			paths[model.TargetChrome] = path
			entries[model.TargetChrome] = manifest.Latest[model.TargetChrome]
		}
	}
	if containsTarget(targets, model.TargetEdge) {
		path, err := a.ensurePackage(operationCtx, model.TargetEdge, manifest.Latest[model.TargetEdge])
		if err != nil {
			packageErrors[model.TargetEdge] = err
		} else {
			paths[model.TargetEdge] = path
			entries[model.TargetEdge] = manifest.Latest[model.TargetEdge]
		}
	}

	for index, target := range targets {
		if err := operationCtx.Err(); err != nil {
			return a.finishOperation(op, err)
		}
		registryTarget := target
		if target == model.TargetSteam {
			registryTarget = model.TargetChrome
		}
		if packageErr := packageErrors[registryTarget]; packageErr != nil {
			a.addResult(op, model.TargetResult{Target: target, Success: false, State: "安装失败", Message: packageErr.Error()})
			continue
		}
		entry := entries[registryTarget]
		var prepare model.PrepareRegistration
		if target == model.TargetChrome || target == model.TargetEdge {
			prepare = func(ctx context.Context) (func() error, error) {
				a.setOperation(op, "正在检查扩展卸载记录", float64(index)/float64(len(targets)))
				profile := req.BrowserProfiles[target]
				extension, err := browserflow.ReadExtensionStatus(target, entry.ExtensionID)
				if err != nil {
					return nil, err
				}
				if extension.Version != "" {
					if err := checkDowngrade(target, extension.Version, entry.Version); err != nil {
						return nil, err
					}
				}
				closeBrowser := containsTarget(req.CloseTargets, target)
				force := containsTarget(req.ForceCloseTargets, target)
				if closeBrowser {
					stage := "正在请求 " + browserflow.DisplayName(target) + " 正常退出"
					if force {
						stage = "正在强制退出 " + browserflow.DisplayName(target)
					}
					a.setOperation(op, stage, float64(index)/float64(len(targets)))
				}
				return browserflow.PrepareBrowser(ctx, browserflow.NativeDeps(), target, entry.ExtensionID, profile, closeBrowser, force)
			}
		}
		if err := a.installRegistry(operationCtx, registryTarget, entry, paths[registryTarget], prepare); err != nil {
			a.addResult(op, model.TargetResult{Target: target, Success: false, State: "安装失败", Message: err.Error(), NeedsForceClose: errors.Is(err, browserflow.ErrStillRunning)})
			continue
		}
		state := "已注册"
		message := model.RegistryCompleteMessage(target)
		a.addResult(op, model.TargetResult{Target: target, Success: true, State: state, Version: entry.Version, Message: message})
		a.setOperation(op, "写入注册表", float64(index+1)/float64(len(targets)))
	}
	return a.finishOperation(op, nil)
}

func (a *App) ensurePackage(ctx context.Context, target model.Target, entry model.ReleaseEntry) (_ string, err error) {
	path, err := storage.PackagePath(target, entry.Version)
	if err != nil {
		return "", err
	}
	if stat, statErr := os.Stat(path); statErr == nil && stat.Size() == entry.Size {
		if _, verifyErr := packageverify.VerifyFile(path, entry); verifyErr == nil {
			return path, nil
		} else {
			var readErr *os.PathError
			if errors.As(verifyErr, &readErr) && !os.IsNotExist(readErr) {
				return "", fmt.Errorf("读取缓存扩展包失败：%w", verifyErr)
			}
		}
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return "", fmt.Errorf("检查缓存扩展包失败：%w", statErr)
	}
	file, err := os.CreateTemp(filepath.Dir(path), "extension-*.crx.part")
	if err != nil {
		return "", fmt.Errorf("创建临时包失败：%w", err)
	}
	part := file.Name()
	defer func() {
		if err != nil {
			if cleanupErr := os.Remove(part); cleanupErr != nil && !os.IsNotExist(cleanupErr) {
				err = errors.Join(err, fmt.Errorf("清理临时扩展包失败：%w", cleanupErr))
			}
		}
	}()
	downloadErr := release.DownloadWithRetry(ctx, release.DownloadAttempts, func() error {
		if err := file.Truncate(0); err != nil {
			return fmt.Errorf("清空临时扩展包失败：%w", err)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("定位临时扩展包失败：%w", err)
		}
		_, err := a.releases.Download(ctx, target, entry, file)
		return err
	})
	closeErr := file.Close()
	if closeErr != nil {
		closeErr = fmt.Errorf("关闭临时扩展包失败：%w", closeErr)
	}
	if err := errors.Join(release.FriendlyDownloadError(target, downloadErr), closeErr); err != nil {
		return "", err
	}
	if _, err := packageverify.VerifyFile(part, entry); err != nil {
		return "", fmt.Errorf("%s 包校验失败：%w", target, err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(part, path); err != nil {
		return "", fmt.Errorf("移动 %s 包失败：%w", target, err)
	}
	return path, nil
}

// registrationInfo 只读判断当前用户写入 CRX 是否会生效，保留其他来源的登记及其诊断
func (a *App) registrationInfo(ctx context.Context, target model.Target, entry model.ReleaseEntry) (*model.BrowserRegistrationStatus, error) {
	reader, ok := a.registry.(registry.BrowserRegistrationReader)
	if !ok {
		return nil, nil
	}
	info, err := reader.ReadBrowserRegistration(ctx, target, entry.ExtensionID)
	if err != nil || info == nil {
		return nil, err
	}
	switch {
	case info.Source == "machine" || info.Source == "both":
		info.Conflict = "已有机器级登记，无法确认当前用户的 CRX 会生效。请先核对机器级来源。"
	case info.Mode == "update_url":
		info.Conflict = "当前登记含 update_url，写入本地 CRX 无法替换更新来源。请先核对更新地址。"
	case info.Version != "":
		if err := checkDowngrade(target, info.Version, entry.Version); err != nil {
			info.Conflict = err.Error()
		}
	}
	return info, nil
}

func checkDowngrade(target model.Target, current, requested string) error {
	comparison, err := release.CompareVersions(current, requested)
	if err != nil {
		return err
	}
	if comparison > 0 {
		return fmt.Errorf("本地 %s 版本 %s 较新，不执行降级到 %s", target, current, requested)
	}
	return nil
}

// 退出前、事务内和写后复核共用同一条来源判断，不能仅凭 HKCU 回读成功就认定登记有效
func (a *App) checkSource(ctx context.Context, target model.Target, entry model.ReleaseEntry) error {
	info, err := a.registrationInfo(ctx, target, entry)
	if err != nil {
		return err
	}
	if info != nil && info.Conflict != "" {
		return errors.New(info.Conflict)
	}
	return ctx.Err()
}

func (a *App) registryPlan(ctx context.Context, target model.Target, entry model.ReleaseEntry) (model.RegistryEntry, bool, error) {
	if err := a.checkSource(ctx, target, entry); err != nil {
		return model.RegistryEntry{}, false, err
	}
	previous, existed, err := a.registry.Read(ctx, target, entry.ExtensionID)
	if err != nil || !existed {
		return previous, existed, err
	}
	if previous.UpdateURLOnly || previous.HasUpdateURL {
		return previous, true, fmt.Errorf("已有 update_url 登记，未修改更新来源")
	}
	if !previous.VersionMissing && previous.Version != "" {
		err = checkDowngrade(target, previous.Version, entry.Version)
	}
	return previous, true, err
}

func (a *App) planWrite(ctx context.Context, target model.Target, entry model.ReleaseEntry, path string) (previous model.RegistryEntry, existed, unchanged bool, err error) {
	previous, existed, err = a.registryPlan(ctx, target, entry)
	if err != nil {
		return
	}
	unchanged = existed && !previous.PathMissing && !previous.VersionMissing && previous.Path == path && previous.Version == entry.Version
	if checker, ok := a.registry.(registry.WriteAccessChecker); ok && !unchanged {
		err = checker.CheckWriteAccess(ctx, target, entry.ExtensionID)
	}
	return
}

func (a *App) installRegistry(ctx context.Context, target model.Target, entry model.ReleaseEntry, path string, prepare model.PrepareRegistration) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := entry.ExtensionID
	if locker, ok := a.registry.(registry.InstallLocker); ok {
		unlock, lockErr := locker.LockInstall(ctx, target, id)
		if lockErr != nil {
			return fmt.Errorf("等待 %s 扩展注册表写入失败：%w", target, lockErr)
		}
		defer func() {
			if releaseErr := unlock(); releaseErr != nil {
				err = errors.Join(err, fmt.Errorf("释放 %s 扩展注册表事务失败：%w", target, releaseErr))
			}
		}()
	}
	previous, existed, unchanged, err := a.planWrite(ctx, target, entry, path)
	if err != nil {
		return err
	}
	if prepare != nil {
		restore, prepareErr := prepare(ctx)
		if restore != nil {
			defer func() {
				if err != nil {
					if restoreErr := restore(); restoreErr != nil {
						err = errors.Join(err, fmt.Errorf("恢复扩展卸载记录失败：%w", restoreErr))
					}
				}
			}()
		}
		if prepareErr != nil {
			return prepareErr
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	expected := model.RegistryEntry{Path: path, Version: entry.Version}
	// 同版本只修复包和缺失或错误的登记，重复写相同值无法要求宿主重新解包
	if unchanged {
		return a.verifyRegistry(ctx, target, id, expected)
	}
	if prepare != nil {
		// 退出浏览器可能需要等待，期间第三方可能已经接管登记，不能覆盖它
		latest, exists, err := a.registryPlan(ctx, target, entry)
		if err != nil {
			return err
		}
		if existed != exists || latest != previous {
			return fmt.Errorf("准备期间扩展登记已变化，请重新检查")
		}
	}
	err = a.registry.Write(ctx, target, id, expected)
	partial := err != nil
	if err == nil {
		err = ctx.Err()
		if err == nil {
			err = a.verifyRegistry(ctx, target, id, expected)
		}
		if err == nil {
			return nil
		}
	}
	// Windows path、version 分开写入，写操作报错也可能留下部分结果
	if restoreErr := a.rollbackRegistry(context.WithoutCancel(ctx), target, id, previous, expected, existed, partial); restoreErr != nil {
		return errors.Join(err, fmt.Errorf("恢复注册表旧值失败：%w", restoreErr))
	}
	return err
}

// 互斥锁只约束本安装器。写后再次读取，其他程序接管或删除的值不能用旧快照覆盖
func (a *App) rollbackRegistry(ctx context.Context, target model.Target, id string, before, want model.RegistryEntry, existed, partial bool) error {
	current, ok, err := a.registry.Read(ctx, target, id)
	if err != nil {
		return err
	}
	if !ok && !existed || ok && existed && current == before {
		return nil
	}
	pathMatch := current.Path == want.Path && !current.PathMissing
	versionMatch := current.Version == want.Version && !current.VersionMissing
	if partial {
		// Windows 先写 path，失败时 version 可能仍为原值或不存在
		versionMatch = versionMatch || current.Version == before.Version && (!existed || current.VersionMissing == before.VersionMissing)
		pathMatch = pathMatch || !existed && current.PathMissing && current.VersionMissing
	}
	if !ok || !pathMatch || !versionMatch {
		return fmt.Errorf("登记已被其他程序更改，保留当前值，请重新检查")
	}
	return a.registry.Restore(ctx, target, id, before, existed)
}

func (a *App) verifyRegistry(ctx context.Context, target model.Target, id string, want model.RegistryEntry) error {
	if err := a.checkSource(ctx, target, model.ReleaseEntry{ExtensionID: id, Version: want.Version}); err != nil {
		return err
	}
	actual, ok, err := a.registry.Read(ctx, target, id)
	if err != nil {
		return err
	}
	if !ok || actual.HasUpdateURL || actual.UpdateURLOnly || actual.PathMissing || actual.VersionMissing || actual.Path != want.Path || actual.Version != want.Version {
		return fmt.Errorf("注册表写入校验失败：包路径或版本与已验证的扩展包不一致")
	}
	return ctx.Err()
}

// GetOperationStatus returns the last low-frequency operation state
func (a *App) GetOperationStatus() model.OperationStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation == nil {
		return model.OperationStatus{Stage: "空闲"}
	}
	status := a.operation.status
	status.Results = append([]model.TargetResult(nil), status.Results...)
	return status
}

// CancelOperation cancels only an active download or validation transaction
func (a *App) CancelOperation() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation != nil && a.operation.status.Running {
		a.operation.cancel()
	}
}

// shutdown 等待正在取消的安装操作完成恢复，再允许 Wails 退出
func (a *App) shutdown() {
	a.mu.Lock()
	a.shuttingDown = true
	op := a.operation
	if op != nil {
		op.cancel()
	}
	a.mu.Unlock()
	if op != nil {
		<-op.done
	}
}

func (a *App) setOperation(op *operation, stage string, progress float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation == op {
		a.operation.status.Stage = stage
		a.operation.status.Progress = progress
	}
}

func (a *App) addResult(op *operation, result model.TargetResult) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation == op {
		a.operation.status.Results = append(a.operation.status.Results, result)
	}
}

func (a *App) finishOperation(op *operation, err error) (model.OperationStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.operation == op {
		a.operation.status.Running = false
		if err != nil {
			a.operation.status.Error = err.Error()
			a.operation.status.Stage = "失败"
		} else {
			failed := 0
			succeeded := 0
			for _, result := range a.operation.status.Results {
				if result.Success {
					succeeded++
				} else {
					failed++
				}
			}
			switch {
			case failed == 0:
				a.operation.status.Stage = "完成"
			case succeeded == 0:
				a.operation.status.Stage = "失败"
				a.operation.status.Error = "所有安装目标均失败"
			default:
				a.operation.status.Stage = "部分成功"
				a.operation.status.Error = fmt.Sprintf("%d 个安装目标失败", failed)
			}
			a.operation.status.Progress = 1
		}
		status := a.operation.status
		return status, err
	}
	return model.OperationStatus{}, err
}

func uniqueTargets(targets []model.Target) []model.Target {
	seen := make(map[model.Target]bool)
	result := make([]model.Target, 0, len(targets))
	for _, target := range targets {
		if !seen[target] {
			seen[target] = true
			result = append(result, target)
		}
	}
	return result
}

func containsTarget(targets []model.Target, target model.Target) bool {
	for _, value := range targets {
		if value == target {
			return true
		}
	}
	return false
}
