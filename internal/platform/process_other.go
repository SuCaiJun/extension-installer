//go:build !windows

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

func configureHiddenWindow(cmd *exec.Cmd) {}

func ShowStartupError(error) {}

func StartupDiagnosticLocation() (string, string, error) {
	return os.TempDir(), "", nil
}

func currentSession() (uint32, error) {
	return 0, fmt.Errorf("扩展安装器只支持 Windows")
}

func closeBrowserWindows(context.Context, string) error {
	return fmt.Errorf("扩展安装器只支持 Windows")
}

func inspectSteamProcesses(context.Context, string, bool) (steamProcesses, error) {
	return steamProcesses{}, fmt.Errorf("扩展安装器只支持 Windows")
}

func terminateSteamWebHelpers(context.Context, string, []uint32) error {
	return fmt.Errorf("扩展安装器只支持 Windows")
}

func CheckSteamCEFPort(uint16) error {
	return fmt.Errorf("扩展安装器只支持 Windows")
}
