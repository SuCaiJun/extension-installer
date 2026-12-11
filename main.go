//go:build !windows || !386

package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/platform"
	"steam-buff-extension-installer/internal/steam"
	"steam-buff-extension-installer/internal/steamflow"
	"steam-buff-extension-installer/internal/storage"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed frontend/src/assets/icon.png
var appIcon []byte

func main() {
	dataDir, err := storage.Root()
	if err != nil {
		failStartup("", err)
	}
	// WebView2 默认按 exe 文件名选目录，安装器各构建版统一使用当前用户的应用目录
	webviewDir := filepath.Join(dataDir, "WebView2")
	if err := os.MkdirAll(webviewDir, 0700); err != nil {
		failStartup(dataDir, fmt.Errorf("创建 WebView2 用户数据目录失败：%w", err))
	}
	service, err := NewApp()
	if err != nil {
		failStartup(dataDir, err)
	}
	var runtimeReady atomic.Bool
	app := application.New(application.Options{
		Name:        "Steam Buff 扩展安装器",
		Description: "Steam Buff Chrome、Edge、Steam 扩展安装器",
		Icon:        appIcon,
		Services:    []application.Service{application.NewService(service)},
		Assets:      application.AssetOptions{Handler: application.BundledAssetFileServer(assets), DisableLogging: true},
		Windows: application.WindowsOptions{
			WebviewUserDataPath: webviewDir,
		},
		ErrorHandler: func(err error) {
			var fatal *application.FatalError
			if !runtimeReady.Load() || errors.As(err, &fatal) {
				failStartup(dataDir, fmt.Errorf("创建安装器窗口失败：%w", err))
			}
			log.Printf("安装器窗口：%v", err)
		},
		OnShutdown: service.shutdown,
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Steam Buff 扩展安装器",
		Width:            900,
		Height:           640,
		MinWidth:         780,
		MinHeight:        520,
		Frameless:        true,
		InitialPosition:  application.WindowCentered,
		URL:              "/",
		BackgroundColour: application.NewRGB(243, 243, 243),
	})
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		runtimeReady.Store(true)
	})
	service.steamEnablePromptChanged = func() {
		// 关闭窗口会等待安装退出，不能在安装协程中同步等窗口线程
		application.InvokeAsync(func() {
			if !window.IsVisible() {
				return
			}
			waiting := service.currentSteam().Stage == model.SteamWaitingForEnable
			window.SetAlwaysOnTop(waiting)
			if waiting {
				window.UnMinimise()
			}
		})
	}
	if err := app.Run(); err != nil {
		failStartup(dataDir, err)
	}
}

func failStartup(dataDir string, err error) {
	detail := fmt.Errorf("Steam Buff 扩展安装器 v%s：%w", Version, err)
	log.Print(detail)
	path, advice, logErr := writeStartupDiagnostic(dataDir, detail.Error()+"\r\n")
	if logErr != nil {
		detail = errors.Join(detail, fmt.Errorf("写入启动诊断失败：%w", logErr))
	} else {
		detail = fmt.Errorf("%w\r\n\r\n诊断文件见 %s", detail, path)
	}
	if advice != "" {
		detail = fmt.Errorf("%w\r\n\r\n%s", detail, advice)
	}
	platform.ShowStartupError(detail)
	os.Exit(1)
}

func writeStartupDiagnostic(dataDir, message string) (string, string, error) {
	var primaryErr error
	if dataDir != "" {
		path := filepath.Join(dataDir, "startup-error.log")
		primaryErr = os.WriteFile(path, []byte(message), 0600)
		if primaryErr == nil {
			return path, "", nil
		}
		if !errors.Is(primaryErr, os.ErrPermission) && !errors.Is(primaryErr, os.ErrNotExist) {
			return "", "", primaryErr
		}
	}

	dir, advice, err := platform.StartupDiagnosticLocation()
	if err != nil {
		return "", advice, errors.Join(primaryErr, err)
	}
	file, err := os.CreateTemp(dir, "steam-buff-installer-startup-*.log")
	if err != nil {
		return "", advice, errors.Join(primaryErr, err)
	}
	_, writeErr := file.WriteString(message)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", advice, errors.Join(primaryErr, err)
	}
	return file.Name(), advice, nil
}

// CopySteamDiagnostic 只在用户主动复制时读取扩展管理页的开发者模式
func (a *App) CopySteamDiagnostic(ctx context.Context, text string) error {
	if targetID := a.currentSteam().TargetID; targetID != "" {
		probeCtx, cancel := context.WithTimeout(ctx, steam.ProbeTimeout)
		mode, err := readDeveloperModeDiagnostic(probeCtx, targetID)
		cancel()
		if err != nil {
			text += "\n扩展页开发者模式未能读取：" + err.Error()
		} else if mode == nil {
			text += "\n扩展页开发者模式：当前管理页不提供读数"
		} else if *mode {
			text += "\n扩展页开发者模式：开启"
		} else {
			text += "\n扩展页开发者模式：关闭"
		}
	}
	if !application.Get().Clipboard.SetText(text) {
		return errors.New("剪贴板暂时不可写，请重试")
	}
	return nil
}

func readDeveloperModeDiagnostic(ctx context.Context, targetID string) (*bool, error) {
	cef := steamflow.RealCEF{}
	targets, err := cef.ListTargets(ctx)
	if err != nil {
		return nil, err
	}
	for _, target := range targets {
		if target.ID == targetID {
			if page, ok := steam.FindExtensionsPage([]steam.Target{target}); ok {
				return cef.ReadDeveloperMode(ctx, page)
			}
			break
		}
	}
	return nil, errors.New("原扩展管理页已不可用")
}
