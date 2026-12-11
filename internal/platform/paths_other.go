//go:build !windows

package platform

import "fmt"

func SteamExecutable() (string, error)  { return "", fmt.Errorf("扩展安装器只支持 Windows") }
func SteamInstallPath() (string, error) { return "", fmt.Errorf("扩展安装器只支持 Windows") }
