//go:build windows

package registry

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"steam-buff-extension-installer/internal/model"
	"steam-buff-extension-installer/internal/release"
)

type Windows struct{}

func NewWindows() *Windows { return &Windows{} }

func (*Windows) LockInstall(ctx context.Context, target model.Target, extensionID string) (func() error, error) {
	key, err := root(target)
	if err != nil {
		return nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	scope := sha256.Sum256([]byte(user.User.Sid.String() + "|" + strings.ToLower(key+"|"+extensionID)))
	name := windows.StringToUTF16Ptr(fmt.Sprintf(`Global\SteamBuff-ExtensionRegistry-%x`, scope))
	mutex, err := windows.CreateMutex(nil, false, name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, err
	}

	// Windows mutex 由获取它的线程释放，事务执行期间保留该线程
	runtime.LockOSThread()
	for ctx.Err() == nil {
		result, waitErr := windows.WaitForSingleObject(mutex, 200)
		if waitErr != nil {
			err = waitErr
			break
		}
		if result == windows.WAIT_OBJECT_0 || result == windows.WAIT_ABANDONED {
			return func() error {
				defer runtime.UnlockOSThread()
				return errors.Join(windows.ReleaseMutex(mutex), windows.CloseHandle(mutex))
			}, nil
		}
		if result != uint32(windows.WAIT_TIMEOUT) {
			err = fmt.Errorf("等待注册表事务返回 Windows 状态 %d", result)
			break
		}
		err = nil
	}
	runtime.UnlockOSThread()
	return nil, errors.Join(err, ctx.Err(), windows.CloseHandle(mutex))
}

func root(target model.Target) (string, error) {
	switch target {
	case model.TargetChrome, model.TargetSteam:
		return `Software\Google\Chrome\Extensions`, nil
	case model.TargetEdge:
		return `Software\Microsoft\Edge\Extensions`, nil
	default:
		return "", fmt.Errorf("不支持的注册表目标：%q", target)
	}
}

func (w *Windows) Read(_ context.Context, target model.Target, extensionID string) (model.RegistryEntry, bool, error) {
	path, err := root(target)
	if err != nil {
		return model.RegistryEntry{}, false, err
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path+`\`+extensionID, registry.QUERY_VALUE)
	if err == registry.ErrNotExist {
		return model.RegistryEntry{}, false, nil
	}
	if err != nil {
		return model.RegistryEntry{}, false, fmt.Errorf("读取 %s 注册表失败：%w", target, err)
	}
	defer key.Close()
	crxPath, pathType, err := key.GetStringValue("path")
	pathMissing := errors.Is(err, registry.ErrNotExist)
	if err != nil && !pathMissing {
		return model.RegistryEntry{}, true, fmt.Errorf("读取 %s 注册表 path 失败：%w", target, err)
	}
	version, versionType, err := key.GetStringValue("version")
	versionMissing := errors.Is(err, registry.ErrNotExist)
	if err != nil && !versionMissing {
		return model.RegistryEntry{}, true, fmt.Errorf("读取 %s 注册表 version 失败：%w", target, err)
	}
	_, _, urlErr := key.GetStringValue("update_url")
	if urlErr != nil && !errors.Is(urlErr, registry.ErrNotExist) {
		return model.RegistryEntry{}, true, fmt.Errorf("读取 %s 注册表 update_url 失败：%w", target, urlErr)
	}
	return model.RegistryEntry{
		Path: crxPath, Version: version, PathMissing: pathMissing, VersionMissing: versionMissing,
		PathType: pathType, VersionType: versionType, HasUpdateURL: urlErr == nil, UpdateURLOnly: pathMissing && versionMissing && urlErr == nil,
	}, true, nil
}

func (*Windows) ReadBrowserRegistration(_ context.Context, target model.Target, extensionID string) (*model.BrowserRegistrationStatus, error) {
	path, err := root(target)
	if err != nil {
		return nil, err
	}
	path += `\` + extensionID
	machine, machineErr := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.READ|registry.WOW64_32KEY)
	if machineErr == nil {
		defer machine.Close()
		// Chromium 的 Windows Chrome 加载器优先使用 32 位机器级登记
		if target == model.TargetChrome {
			return readBrowserRegistration(machine.GetStringValue, "machine")
		}
	}
	if machineErr != nil && !errors.Is(machineErr, registry.ErrNotExist) {
		return nil, fmt.Errorf("读取机器级扩展登记失败：%w", machineErr)
	}
	user, userErr := registry.OpenKey(registry.CURRENT_USER, path, registry.READ)
	if userErr == nil {
		defer user.Close()
		if machineErr == nil {
			// Edge 文档没有说明两级条目并存时的选择规则
			return &model.BrowserRegistrationStatus{Source: "both"}, nil
		}
		return readBrowserRegistration(user.GetStringValue, "user")
	}
	if !errors.Is(userErr, registry.ErrNotExist) {
		return nil, fmt.Errorf("读取用户级扩展登记失败：%w", userErr)
	}
	if machineErr == nil {
		return readBrowserRegistration(machine.GetStringValue, "machine")
	}
	return nil, nil
}

func readBrowserRegistration(getStringValue func(string) (string, uint32, error), source string) (*model.BrowserRegistrationStatus, error) {
	status := &model.BrowserRegistrationStatus{Source: source}
	updateURL, _, urlErr := getStringValue("update_url")
	if urlErr == nil {
		status.Mode = "update_url"
		if updateURL == "" {
			status.Message = "登记的更新地址为空"
		}
		return status, nil
	}
	if !errors.Is(urlErr, registry.ErrNotExist) {
		return nil, fmt.Errorf("读取扩展登记的更新地址失败：%w", urlErr)
	}
	path, pathType, pathErr := getStringValue("path")
	if pathErr != nil && !errors.Is(pathErr, registry.ErrNotExist) {
		return nil, fmt.Errorf("读取扩展登记的包路径失败：%w", pathErr)
	}
	version, _, versionErr := getStringValue("version")
	if versionErr != nil && !errors.Is(versionErr, registry.ErrNotExist) {
		return nil, fmt.Errorf("读取扩展登记的版本失败：%w", versionErr)
	}
	status.Version = version
	status.Mode = "crx"
	if path == "" || version == "" {
		status.Mode = "incomplete"
	} else if source == "machine" {
		var err error
		if pathType == registry.EXPAND_SZ {
			path, err = registry.ExpandString(path)
		}
		if err == nil {
			err = verifyMachineRegistration(path, version)
		}
		if err != nil {
			status.Mode = "invalid_crx"
			status.Message = "无法采用机器级 CRX 登记：" + err.Error()
		}
	}
	return status, nil
}

func verifyMachineRegistration(path, version string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("扩展包路径不是绝对路径")
	}
	if _, err := release.ParseVersion(version); err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	info, statErr := file.Stat()
	if err := errors.Join(statErr, file.Close()); err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("登记的扩展包不是普通文件")
	}
	return nil
}

// CheckWriteAccess 检查现有项的写值权限，缺项时检查最近已存在的父键能否创建子键
func (*Windows) CheckWriteAccess(ctx context.Context, target model.Target, extensionID string) error {
	parent, err := root(target)
	if err != nil {
		return err
	}
	path := parent + `\` + extensionID
	access := uint32(registry.SET_VALUE | registry.QUERY_VALUE)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		key, err := registry.OpenKey(registry.CURRENT_USER, path, access)
		if err == nil {
			return key.Close()
		}
		n := strings.LastIndexByte(path, '\\')
		if !errors.Is(err, registry.ErrNotExist) || n < 0 {
			return fmt.Errorf("无法写入当前用户的 %s 扩展登记：%w", target, err)
		}
		path, access = path[:n], registry.CREATE_SUB_KEY
	}
}

func (w *Windows) Write(_ context.Context, target model.Target, extensionID string, entry model.RegistryEntry) error {
	path, err := root(target)
	if err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path+`\`+extensionID, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("写入 %s 注册表失败：%w", target, err)
	}
	defer key.Close()
	if err := key.SetStringValue("path", entry.Path); err != nil {
		return fmt.Errorf("写入 %s 注册表 path 失败：%w", target, err)
	}
	if err := key.SetStringValue("version", entry.Version); err != nil {
		return fmt.Errorf("写入 %s 注册表 version 失败：%w", target, err)
	}
	return nil
}

func (w *Windows) Restore(_ context.Context, target model.Target, extensionID string, previous model.RegistryEntry, existed bool) error {
	path, err := root(target)
	if err != nil {
		return err
	}
	path += `\` + extensionID
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if !existed {
		previous.PathMissing, previous.VersionMissing = true, true
	}
	err = errors.Join(
		restoreValue(key, "path", previous.Path, previous.PathType, previous.PathMissing),
		restoreValue(key, "version", previous.Version, previous.VersionType, previous.VersionMissing),
	)
	if err != nil || existed {
		return err
	}
	// 第三方可能在校验期间新增了 update_url 或其他值，只有本次新建且已空的键可以清理
	info, err := key.Stat()
	if err != nil || info.ValueCount != 0 || info.SubKeyCount != 0 {
		return err
	}
	return registry.DeleteKey(registry.CURRENT_USER, path)
}

func restoreValue(key registry.Key, name, value string, valueType uint32, missing bool) error {
	var err error
	switch {
	case missing:
		err = key.DeleteValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
	case valueType == registry.EXPAND_SZ:
		err = key.SetExpandStringValue(name, value)
	default:
		err = key.SetStringValue(name, value)
	}
	if err != nil {
		return fmt.Errorf("恢复 %s 失败：%w", name, err)
	}
	return nil
}
