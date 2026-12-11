package browserflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/platform"
	steamcdp "steam-buff-extension-installer/internal/steam"
)

const ExitTimeout = 30 * time.Second

type Deps struct {
	PrefsRoot       func(target model.Target) (string, error)
	HasUninstall    func(root, extensionID string) (bool, error)
	RemoveUninstall func(root, extensionID string) (func() error, error)
	ProcessRunning  func(ctx context.Context, image string) (bool, error)
	CloseImage      func(ctx context.Context, image string) error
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
			return nil, fmt.Errorf("关闭 %s 失败：%w", name, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	restore, err := removeFn(root, extensionID)
	if err != nil {
		return nil, fmt.Errorf("清理 %s 扩展卸载记录失败：%w", name, err)
	}
	return restore, nil
}
