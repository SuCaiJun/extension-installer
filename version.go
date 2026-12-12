package main

import "steam-buff-extension-installer/internal/release"

// Version 是安装器的唯一版本入口，Windows 构建同步前端、可执行文件和本地发布信息
const Version = "1.2.2"

func installerUpdateAvailable(latest string) bool {
	cmp, err := release.CompareVersions(Version, latest)
	return err == nil && cmp < 0
}
