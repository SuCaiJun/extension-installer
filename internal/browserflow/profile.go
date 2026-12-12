package browserflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/release"
	steamcdp "steam-buff-extension-installer/internal/steam"
)

const (
	disableCorrupted         = 1 << 10
	disableExternalExtension = 1 << 13
	unpackedManifestLocation = 4
)

type browserPreferences struct {
	Extensions struct {
		Settings           map[string]json.RawMessage `json:"settings"`
		ExternalUninstalls []string                   `json:"external_uninstalls"`
	} `json:"extensions"`
}

type storedManifest struct {
	Version string `json:"version"`
}

type storedExtension struct {
	Manifest       storedManifest  `json:"manifest"`
	Location       int             `json:"location"`
	Path           string          `json:"path"`
	State          *int            `json:"state"`
	DisableReasons json.RawMessage `json:"disable_reasons"`
}

// ReadExtensionStatus 只读最近使用的配置中指定扩展的记录
// 配置缺失时返回 unknown，结构或读写错误交给调用方显示
func ReadExtensionStatus(target model.Target, extensionID string) (model.BrowserExtensionStatus, error) {
	dir, err := PreferencesRoot(target)
	if err != nil {
		return model.BrowserExtensionStatus{StateCode: model.BrowserUnknown}, err
	}
	return ReadExtensionStatusInProfile(dir, extensionID)
}

// ReadExtensionStatusInProfile 使用调用方预检时解析出的同一份配置
func ReadExtensionStatusInProfile(dir, extensionID string) (model.BrowserExtensionStatus, error) {
	status := model.BrowserExtensionStatus{StateCode: model.BrowserUnknown, Profile: filepath.Base(dir)}
	regular, err := readBrowserJSON[browserPreferences](filepath.Join(dir, "Preferences"))
	if err != nil {
		return status, err
	}
	protected, err := readBrowserJSON[browserPreferences](filepath.Join(dir, "Secure Preferences"))
	if err != nil {
		return status, err
	}
	if regular == nil && protected == nil {
		return status, nil
	}

	var settings map[string]json.RawMessage
	uninstalled := false
	if regular != nil {
		settings = regular.Extensions.Settings
		uninstalled = slices.Contains(regular.Extensions.ExternalUninstalls, extensionID)
	}
	// extensions.settings 是一个完整的 preference，由受保护的值优先提供
	if protected != nil && protected.Extensions.Settings != nil {
		settings = protected.Extensions.Settings
	}
	raw, ok := settings[extensionID]
	if !ok {
		status.StateCode = model.BrowserNotInstalled
		if uninstalled {
			status.StateCode = model.BrowserUninstalled
		}
		return status, nil
	}

	var extension *storedExtension
	if err := json.Unmarshal(raw, &extension); err != nil {
		return status, fmt.Errorf("解析浏览器扩展记录失败：%w", err)
	}
	if extension == nil {
		return status, fmt.Errorf("浏览器扩展记录为空")
	}
	reasons, err := readDisableReasons(extension.DisableReasons)
	if err != nil {
		return status, fmt.Errorf("解析扩展停用原因失败：%w", err)
	}
	version, err := extension.installedVersion(dir, extensionID)
	if errors.Is(err, steamcdp.ErrLocalManifestDamaged) {
		status.StateCode = model.BrowserDamaged
		status.Message = err.Error()
		status.Version = extension.Manifest.Version
		return status, nil
	}
	if err != nil {
		return status, err
	}

	status.Version = version
	// 新版 Chromium 用停用原因集合，Steam 仍保存旧版 state 与整数掩码
	switch {
	case reasons&disableCorrupted != 0:
		status.StateCode = model.BrowserDamaged
		status.Message = "宿主已标记扩展文件损坏，请在扩展管理页检查修复选项"
	case reasons == disableExternalExtension:
		status.StateCode = model.BrowserPending
	case reasons != 0 || extension.State != nil && *extension.State == 0:
		status.StateCode = model.BrowserDisabled
	case extension.State == nil || *extension.State == 1:
		status.StateCode = model.BrowserInstalled
	default:
		status.Message = fmt.Sprintf("无法确认扩展状态（state=%d）", *extension.State)
	}
	return status, nil
}

// 只核对当前配置引用的清单，避免把其他版本目录的残留文件当作已载入版本
func (extension *storedExtension) installedVersion(root, id string) (string, error) {
	version := extension.Manifest.Version
	if extension.Path == "" {
		if _, err := release.ParseVersion(version); err != nil {
			return "", errors.Join(steamcdp.ErrLocalManifestDamaged, err)
		}
		return version, nil
	}
	dir := extension.Path
	if extension.Location != unpackedManifestLocation {
		if !filepath.IsLocal(dir) || filepath.Dir(filepath.Clean(dir)) != id {
			return "", fmt.Errorf("扩展目录与配置中的 ID 不一致")
		}
		dir = filepath.Join(root, "Extensions", dir)
	} else if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("开发者扩展目录不是绝对路径")
	}
	disk, err := steamcdp.ReadManifestVersion(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", fmt.Errorf("读取扩展安装清单失败：%w", err)
	}
	if version != "" {
		comparison, err := release.CompareVersions(version, disk)
		if err != nil {
			return "", errors.Join(steamcdp.ErrLocalManifestDamaged, err)
		}
		if comparison != 0 {
			return "", fmt.Errorf("%w：配置版本 %s 与文件版本 %s 不一致", steamcdp.ErrLocalManifestDamaged, version, disk)
		}
	}
	return disk, nil
}

// DescribeInstallation 合并登记与配置证据。没有配置时只能确认登记，配置存在但没有该 ID 才能判断未载入
func DescribeInstallation(status *model.BrowserExtensionStatus, registered bool, latest string) error {
	if registered {
		switch status.StateCode {
		case model.BrowserUnknown:
			if status.Message == "" {
				status.StateCode = model.BrowserRegistered
			}
		case model.BrowserNotInstalled:
			status.StateCode = model.BrowserNotLoaded
		}
	}
	if status.Version != "" && status.StateCode != model.BrowserDamaged {
		comparison, err := release.CompareVersions(status.Version, latest)
		if err != nil {
			return err
		}
		status.VersionComparison = &comparison
	}
	return nil
}

func readDisableReasons(raw json.RawMessage) (uint32, error) {
	if len(raw) == 0 {
		return 0, nil
	}
	if raw[0] == '[' {
		var reasons []uint32
		if err := json.Unmarshal(raw, &reasons); err != nil {
			return 0, err
		}
		var mask uint32
		for _, reason := range reasons {
			mask |= reason
		}
		return mask, nil
	}
	// 较早的 Chromium 把同一字段保存为整数掩码
	var mask *uint32
	if err := json.Unmarshal(raw, &mask); err != nil {
		return 0, err
	}
	if mask == nil {
		return 0, fmt.Errorf("停用原因字段为空")
	}
	return *mask, nil
}

func readBrowserJSON[T any](path string) (*T, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败：%w", filepath.Base(path), err)
	}
	var value *T
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("解析 %s 失败：%w", filepath.Base(path), err)
	}
	if value == nil {
		return nil, fmt.Errorf("%s 内容为空", filepath.Base(path))
	}
	return value, nil
}
