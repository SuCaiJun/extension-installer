package main

import "steam-buff-extension-installer/internal/release"

// Version 是当前安装器版本。发布新安装器时必须同时更新本常量与 server/data/installer.json
const Version = "1.2.1"

func installerUpdateAvailable(latest string) bool {
	cmp, err := release.CompareVersions(Version, latest)
	return err == nil && cmp < 0
}
