//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

func SteamExecutable() (string, error) {
	path, err := SteamInstallPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(path, "steam.exe"), nil
}

func SteamInstallPath() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return "", fmt.Errorf("无法读取 Steam 安装路径：%w", err)
	}
	defer key.Close()
	path, _, err := key.GetStringValue("SteamPath")
	if err != nil {
		return "", fmt.Errorf("读取 Steam 注册表 SteamPath 失败：%w", err)
	}
	if path == "" {
		return "", fmt.Errorf("Steam 注册表 SteamPath 为空")
	}
	path = filepath.Clean(path)
	exe := filepath.Join(path, "steam.exe")
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("无法访问 Steam 可执行文件：%w", err)
	}
	return path, nil
}
