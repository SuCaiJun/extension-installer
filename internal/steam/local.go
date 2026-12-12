package steam

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"steam-buff-extension-installer/internal/release"
)

const maxLocalManifestBytes = 4 << 20

var ErrLocalManifestDamaged = errors.New("本地扩展清单损坏")

// DefaultHTMLCacheRoot 返回已验证的 Steam CEF htmlcache 根目录
func DefaultHTMLCacheRoot() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return "", fmt.Errorf("无法定位 LOCALAPPDATA")
	}
	return filepath.Join(base, "Steam", "htmlcache", "Default"), nil
}

// ReadLocalExtensionVersion 只读取目标扩展 ID 目录下各版本 manifest.json 的 version
// 注: 不打开 chrome://extensions/，也不读取 Local Extension Settings
func ReadLocalExtensionVersion(root, extensionID string) (ExtensionState, error) {
	if root == "" || extensionID == "" || filepath.Base(extensionID) != extensionID {
		return ExtensionState{}, fmt.Errorf("本地扩展路径参数无效")
	}
	dir := filepath.Join(root, "Extensions", extensionID)
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return ExtensionState{Found: false}, nil
		}
		return ExtensionState{}, fmt.Errorf("读取本地扩展目录失败：%w", err)
	}
	if !info.IsDir() {
		return ExtensionState{}, fmt.Errorf("本地扩展路径不是目录")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ExtensionState{}, fmt.Errorf("读取本地扩展目录失败：%w", err)
	}
	var best string
	var damaged error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name(), "manifest.json")
		version, err := ReadManifestVersion(path)
		if err != nil {
			detail := fmt.Errorf("读取本地扩展清单 %s 失败：%w", path, err)
			if !errors.Is(err, ErrLocalManifestDamaged) {
				return ExtensionState{}, detail
			}
			damaged = errors.Join(damaged, detail)
			continue
		}
		if best == "" {
			best = version
			continue
		}
		comparison, err := release.CompareVersions(version, best)
		if err != nil {
			return ExtensionState{}, err
		}
		if comparison > 0 {
			best = version
		}
	}
	if best != "" {
		return ExtensionState{Found: true, ID: extensionID, Version: best}, damaged
	}
	return ExtensionState{Found: false}, damaged
}

// ReadManifestVersion 读取宿主记录指向的清单，缺失或格式错误以 ErrLocalManifestDamaged 标识
func ReadManifestVersion(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", errors.Join(ErrLocalManifestDamaged, err)
		}
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxLocalManifestBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxLocalManifestBytes {
		return "", fmt.Errorf("%w：manifest.json 超过大小上限", ErrLocalManifestDamaged)
	}
	var payload struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return "", errors.Join(ErrLocalManifestDamaged, err)
	}
	if _, err := release.ParseVersion(payload.Version); err != nil {
		return "", errors.Join(ErrLocalManifestDamaged, err)
	}
	return payload.Version, nil
}
