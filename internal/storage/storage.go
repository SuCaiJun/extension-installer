package storage

import (
	"fmt"
	"os"
	"path/filepath"

	"steam-buff-extension-installer/internal/model"
)

func Root() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("无法定位当前用户本地数据目录：%w", err)
		}
		base = dir
	}
	return filepath.Join(base, "SteamBuff", "ExtensionInstaller"), nil
}

func PackagePath(target model.Target, version string) (string, error) {
	root, err := Root()
	if err != nil {
		return "", err
	}
	if !target.Valid() || version == "" || filepath.Base(version) != version {
		return "", fmt.Errorf("包路径参数无效")
	}
	if target == model.TargetSteam {
		target = model.TargetChrome
	}
	dir := filepath.Join(root, "packages", string(target), version)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("创建包目录失败：%w", err)
	}
	return filepath.Join(dir, "extension.crx"), nil
}
