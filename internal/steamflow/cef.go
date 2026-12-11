package steamflow

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"steam-buff-extension-installer/internal/platform"
	steamcdp "steam-buff-extension-installer/internal/steam"
)

type RealCEF struct{}

func (RealCEF) ListTargets(ctx context.Context) ([]steamcdp.Target, error) {
	if err := checkCEFPort(ctx); err != nil {
		return nil, err
	}
	return steamcdp.ListTargets(ctx)
}

func (cef RealCEF) WaitReady(ctx context.Context, timeout time.Duration) error {
	return steamcdp.WaitTargets(ctx, timeout, cef.ListTargets)
}

func (RealCEF) OpenExtensionsPage(ctx context.Context) (steamcdp.Target, error) {
	if err := checkCEFPort(ctx); err != nil {
		return steamcdp.Target{}, err
	}
	return steamcdp.OpenExtensionsPage(ctx)
}

func (RealCEF) ReadExtensionState(ctx context.Context, target steamcdp.Target, extensionID string) (steamcdp.ExtensionState, error) {
	if err := checkTargetAddress(target); err != nil {
		return steamcdp.ExtensionState{}, err
	}
	if err := checkCEFPort(ctx); err != nil {
		return steamcdp.ExtensionState{}, err
	}
	return steamcdp.ReadExtensionState(ctx, target, extensionID)
}

func (RealCEF) ReadDeveloperMode(ctx context.Context, target steamcdp.Target) (*bool, error) {
	if err := checkTargetAddress(target); err != nil {
		return nil, err
	}
	if err := checkCEFPort(ctx); err != nil {
		return nil, err
	}
	return steamcdp.ReadDeveloperMode(ctx, target)
}

func (RealCEF) WaitExtensionsAPI(ctx context.Context, target steamcdp.Target, timeout time.Duration, onConnected func()) error {
	if err := checkTargetAddress(target); err != nil {
		return err
	}
	if err := checkCEFPort(ctx); err != nil {
		return err
	}
	return steamcdp.WaitExtensionsAPI(ctx, target, timeout, onConnected)
}

func (RealCEF) CheckPort(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return platform.CheckSteamCEFPort(steamcdp.DebugPort)
}

func checkCEFPort(ctx context.Context) error {
	err := (RealCEF{}).CheckPort(ctx)
	if errors.Is(err, platform.ErrCEFNotListening) {
		return fmt.Errorf("%w：%w", steamcdp.ErrCEFStarting, err)
	}
	return err
}

func checkTargetAddress(target steamcdp.Target) error {
	address, err := url.Parse(target.WebSocketDebuggerURL)
	if err != nil || address.Scheme != "ws" || address.Host != steamcdp.DebugAddress {
		return fmt.Errorf("Steam CEF 目标的调试地址与 %s 不一致", steamcdp.DebugAddress)
	}
	return nil
}
