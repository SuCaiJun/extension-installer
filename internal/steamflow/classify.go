package steamflow

import (
	"fmt"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/release"
	steamcdp "steam-buff-extension-installer/internal/steam"
)

type VersionKind string

const (
	VersionNotInstalled VersionKind = "not_installed"
	VersionOutdated     VersionKind = "outdated"
	VersionLatest       VersionKind = "latest"
	VersionNewer        VersionKind = "newer"
	VersionDamaged      VersionKind = "damaged"
)

type VersionDecision struct {
	Kind    VersionKind
	Stage   model.SteamStage
	Message string
	Error   string
}

// ClassifyVersion 比较当前配置或本地清单与云端版本
// 注: 不读 Chrome 外部扩展注册表；注册表仅用于安装写入，检查阶段用它会把「已解包新版本但注册表仍旧」误判为损坏
func ClassifyVersion(local steamcdp.ExtensionState, cloud model.ReleaseEntry) (VersionDecision, error) {
	if cloud.ExtensionID == "" || cloud.Version == "" {
		return VersionDecision{}, fmt.Errorf("发布清单缺少有效的 steam 目标")
	}
	if !local.Found {
		return VersionDecision{
			Kind:    VersionNotInstalled,
			Stage:   model.SteamNotInstalled,
			Message: "当前未安装 Steam Buff",
		}, nil
	}
	if local.ID != cloud.ExtensionID {
		return VersionDecision{
			Kind:  VersionDamaged,
			Stage: model.SteamFailed,
			Error: "本地扩展 ID 与发布清单不一致",
		}, fmt.Errorf("本地扩展 ID 与发布清单不一致")
	}
	comparison, err := release.CompareVersions(local.Version, cloud.Version)
	if err != nil {
		return VersionDecision{}, err
	}
	switch {
	case comparison < 0:
		return VersionDecision{
			Kind:    VersionOutdated,
			Stage:   model.SteamOutdated,
			Message: withLocalVersion("当前扩展不是最新版", local.Version),
		}, nil
	case comparison > 0:
		text := withLocalVersion("本地 Steam Buff 版本较新", local.Version) + "，不执行降级"
		return VersionDecision{
			Kind:  VersionNewer,
			Stage: model.SteamFailed,
			Error: text,
		}, fmt.Errorf("%s", text)
	}
	return VersionDecision{
		Kind:    VersionLatest,
		Stage:   model.SteamLatest,
		Message: withLocalVersion("本地当前扩展已是最新版", local.Version),
	}, nil
}

func withLocalVersion(text, version string) string {
	if version == "" {
		return text
	}
	return text + "(" + version + ")"
}

func ProgressFor(stage model.SteamStage) float64 {
	switch stage {
	case model.SteamCheckingVersion:
		return 0.08
	case model.SteamDownloading:
		return 0.2
	case model.SteamCheckingCEFPort:
		return 0.28
	case model.SteamCheckingRegistration:
		return 0.29
	case model.SteamClosing:
		return 0.3
	case model.SteamInstalling:
		return 0.35
	case model.SteamInstalled:
		return 0.45
	case model.SteamLaunchingDebug, model.SteamWaitingCEF:
		return 0.55
	case model.SteamRestarting:
		return 0.65
	case model.SteamWaitingMainWindow, model.SteamMainWindowTimeout:
		return 0.72
	case model.SteamOpeningExtensions:
		return 0.8
	case model.SteamCheckingDevMode:
		return 0.85
	case model.SteamWaitingExtension, model.SteamWaitingForEnable:
		return 0.9
	case model.SteamCompleted:
		return 1
	default:
		return 0
	}
}
