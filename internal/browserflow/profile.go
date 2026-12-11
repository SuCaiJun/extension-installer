package browserflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"steam-buff-extension-installer/internal/model"
)

const (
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
	version, err := extension.installedVersion()
	if err != nil {
		return status, err
	}

	status.Version = version
	switch reasons {
	case 0:
		status.StateCode = model.BrowserInstalled
	case disableExternalExtension:
		status.StateCode = model.BrowserPending
	default:
		status.StateCode = model.BrowserDisabled
	}
	return status, nil
}

func (extension *storedExtension) installedVersion() (string, error) {
	if extension.Manifest.Version != "" {
		return extension.Manifest.Version, nil
	}
	// Chromium 对开发者模式加载的扩展只保存目录，实际版本取该目录的 manifest.json
	if extension.Location == unpackedManifestLocation && filepath.IsAbs(extension.Path) {
		manifest, err := readBrowserJSON[storedManifest](filepath.Join(extension.Path, "manifest.json"))
		if err != nil {
			return "", err
		}
		if manifest != nil && manifest.Version != "" {
			return manifest.Version, nil
		}
	}
	return "", fmt.Errorf("浏览器扩展记录缺少可读取的安装版本")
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
