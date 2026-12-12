package browserflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/platform"
	steamcdp "steam-buff-extension-installer/internal/steam"
)

const ExitTimeout = 30 * time.Second

// ErrStillRunning 只在正常退出超时且再次确认仍有进程时返回，供界面单独征求强制退出授权
var ErrStillRunning = errors.New("浏览器仍在运行，请手动退出后重试")

type Deps struct {
	PrefsRoot       func(target model.Target) (string, error)
	HasUninstall    func(root, extensionID string) (bool, error)
	RemoveUninstall func(root, extensionID string) (func() error, error)
	ProcessRunning  func(ctx context.Context, image string) (bool, error)
	CloseImage      func(ctx context.Context, image string) error
	ForceCloseImage func(ctx context.Context, image string) error
}

func NativeDeps() Deps {
	return Deps{
		PrefsRoot:       PreferencesRoot,
		HasUninstall:    steamcdp.HasExternalUninstall,
		RemoveUninstall: steamcdp.RemoveExternalUninstall,
		ProcessRunning:  platform.ProcessRunning,
		CloseImage: func(ctx context.Context, image string) error {
			return platform.CloseImage(ctx, image, ExitTimeout)
		},
		ForceCloseImage: func(ctx context.Context, image string) error {
			return platform.ForceCloseImage(ctx, image, ExitTimeout)
		},
	}
}

func DisplayName(target model.Target) string {
	switch target {
	case model.TargetChrome:
		return "Chrome"
	case model.TargetEdge:
		return "Edge"
	default:
		return string(target)
	}
}

func ProcessImage(target model.Target) string {
	switch target {
	case model.TargetChrome:
		return "chrome.exe"
	case model.TargetEdge:
		return "msedge.exe"
	default:
		return ""
	}
}

// PreferencesRoot 返回 Local State 记录的最近使用配置
func PreferencesRoot(target model.Target) (string, error) {
	root, err := userDataRoot(target)
	if err != nil {
		return "", err
	}
	type localState struct {
		Profile struct {
			LastUsed string `json:"last_used"`
		} `json:"profile"`
	}
	local, err := readBrowserJSON[localState](filepath.Join(root, "Local State"))
	if err != nil {
		return "", err
	}
	profile := "Default"
	// Chromium 在首次启动或记录为 System Profile 时使用 Default
	if local != nil && local.Profile.LastUsed != "" && local.Profile.LastUsed != "System Profile" {
		profile = local.Profile.LastUsed
	}
	return profilePath(root, target, profile)
}

// ProfileRoot 定位安装时已确认的配置，供结果页复核
func ProfileRoot(target model.Target, profile string) (string, error) {
	root, err := userDataRoot(target)
	if err != nil {
		return "", err
	}
	return profilePath(root, target, profile)
}

func profilePath(root string, target model.Target, profile string) (string, error) {
	if !filepath.IsLocal(profile) || filepath.Base(profile) != profile || profile == "." {
		return "", fmt.Errorf("%s 浏览器配置目录无效", DisplayName(target))
	}
	return filepath.Join(root, profile), nil
}

func userDataRoot(target model.Target) (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", fmt.Errorf("无法定位 LOCALAPPDATA")
	}
	switch target {
	case model.TargetChrome:
		return filepath.Join(base, "Google", "Chrome", "User Data"), nil
	case model.TargetEdge:
		return filepath.Join(base, "Microsoft", "Edge", "User Data"), nil
	default:
		return "", fmt.Errorf("不支持的浏览器目标：%q", target)
	}
}

// Prepare 在写注册表前处理 external_uninstalls
// 浏览器正在运行且存在卸载记录时，必须 allowClose 才能关闭并清理；拒绝则不改 Preferences
func Prepare(ctx context.Context, deps Deps, target model.Target, extensionID, expectedProfile string, allowClose bool) (func() error, error) {
	return PrepareBrowser(ctx, deps, target, extensionID, expectedProfile, allowClose, false)
}

// PrepareBrowser 每次重试都重新核对配置、卸载记录和进程。强制操作还需要上一次超时的确认
func PrepareBrowser(ctx context.Context, deps Deps, target model.Target, extensionID, expectedProfile string, allowClose, force bool) (func() error, error) {
	if target != model.TargetChrome && target != model.TargetEdge {
		return nil, nil
	}
	if extensionID == "" {
		return nil, fmt.Errorf("%s 扩展 ID 无效", DisplayName(target))
	}
	rootFn := deps.PrefsRoot
	hasFn := deps.HasUninstall
	removeFn := deps.RemoveUninstall
	runningFn := deps.ProcessRunning
	closeFn := deps.CloseImage
	if force {
		if !allowClose || expectedProfile == "" {
			return nil, fmt.Errorf("强制退出需要确认目标配置")
		}
		closeFn = deps.ForceCloseImage
	}
	if rootFn == nil || hasFn == nil || removeFn == nil || runningFn == nil || closeFn == nil {
		return nil, fmt.Errorf("浏览器安装依赖未就绪")
	}
	root, err := rootFn(target)
	if err != nil {
		return nil, err
	}
	profile := filepath.Base(root)
	name := DisplayName(target)
	if expectedProfile != "" && profile != expectedProfile {
		return nil, fmt.Errorf("%s 配置已由「%s」切换为「%s」，请重新检查后安装", name, expectedProfile, profile)
	}
	has, err := hasFn(root, extensionID)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, nil
	}
	image := ProcessImage(target)
	if image == "" {
		return nil, fmt.Errorf("不支持的浏览器目标：%q", target)
	}
	running, err := runningFn(ctx, image)
	if err != nil {
		return nil, err
	}
	if running {
		if !allowClose {
			return nil, fmt.Errorf("%s 的「%s」配置曾卸载 Steam Buff，需要关闭 %s 后重新安装", name, profile, name)
		}
		if err := closeFn(ctx, image); err != nil {
			if !force && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
				active, checkErr := runningFn(ctx, image)
				if checkErr != nil {
					return nil, errors.Join(err, checkErr)
				}
				if active {
					return nil, fmt.Errorf("%s 正常退出超时：%w（%w）", name, ErrStillRunning, err)
				}
			}
			return nil, fmt.Errorf("关闭 %s 失败：%w", name, err)
		}
		current, err := rootFn(target)
		if err != nil {
			return nil, err
		}
		if current != root {
			return nil, fmt.Errorf("%s 退出期间配置已切换，请重新检查", name)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if active, err := runningFn(ctx, image); err != nil {
		return nil, err
	} else if active {
		return nil, fmt.Errorf("%s 仍在运行，未修改卸载记录", name)
	}
	restore, err := removeFn(root, extensionID)
	if err != nil {
		return nil, fmt.Errorf("清理 %s 扩展卸载记录失败：%w", name, err)
	}
	return restore, nil
}
