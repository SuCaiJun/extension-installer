package platform

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func runCommand(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	configureHiddenWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		err = errors.Join(err, ctx.Err())
		if detail := strings.TrimSpace(string(out)); detail != "" {
			err = fmt.Errorf("%s：%w", detail, err)
		}
	}
	return out, err
}

func ProcessRunning(ctx context.Context, image string) (bool, error) {
	session, err := currentSession()
	if err != nil {
		return false, err
	}
	cmd := exec.CommandContext(ctx, "tasklist", "/FI", "IMAGENAME eq "+image, "/FI", fmt.Sprintf("SESSION eq %d", session), "/FO", "CSV", "/NH")
	out, err := runCommand(ctx, cmd)
	if err != nil {
		return false, fmt.Errorf("读取进程状态失败：%w", err)
	}
	needle := `"` + strings.ToLower(image) + `"`
	return strings.Contains(strings.ToLower(string(out)), needle), nil
}

func WaitProcessStopped(ctx context.Context, image string, timeout time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		running, err := ProcessRunning(waitCtx, image)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return fmt.Errorf("等待 %s 退出超时：%w", image, err)
			}
			return err
		}
		if !running {
			return nil
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("等待 %s 退出超时：%w", image, waitCtx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
}
