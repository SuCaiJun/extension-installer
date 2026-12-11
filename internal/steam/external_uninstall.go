package steam

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const prefsName = "Preferences"

func validatePrefsPath(root, extensionID string) error {
	if root == "" || extensionID == "" || filepath.Base(extensionID) != extensionID {
		return fmt.Errorf("本地扩展路径参数无效")
	}
	return nil
}

func readPrefs(path string) ([]byte, map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("读取 Preferences 失败：%w", err)
	}
	var prefs map[string]json.RawMessage
	if err := json.Unmarshal(data, &prefs); err != nil {
		return nil, nil, fmt.Errorf("Preferences 不是有效 JSON 对象：%w", err)
	}
	if prefs == nil {
		return nil, nil, fmt.Errorf("Preferences 不是 JSON 对象")
	}
	return data, prefs, nil
}

func uninstallList(prefs map[string]json.RawMessage) (map[string]json.RawMessage, []string, error) {
	raw, ok := prefs["extensions"]
	if !ok {
		return nil, nil, nil
	}
	var ext map[string]json.RawMessage
	if err := json.Unmarshal(raw, &ext); err != nil {
		return nil, nil, fmt.Errorf("Preferences extensions 无效：%w", err)
	}
	if ext == nil {
		return nil, nil, fmt.Errorf("Preferences extensions 不是 JSON 对象")
	}
	raw, ok = ext["external_uninstalls"]
	if !ok {
		return ext, nil, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, nil, fmt.Errorf("Preferences external_uninstalls 无效：%w", err)
	}
	if list == nil {
		return nil, nil, fmt.Errorf("Preferences external_uninstalls 不是字符串数组")
	}
	return ext, list, nil
}

// HasExternalUninstall 只读检查 htmlcache Preferences 是否把指定外部扩展记为已卸载
func HasExternalUninstall(root, extensionID string) (bool, error) {
	if err := validatePrefsPath(root, extensionID); err != nil {
		return false, err
	}
	_, prefs, err := readPrefs(filepath.Join(root, prefsName))
	if err != nil {
		return false, err
	}
	if prefs == nil {
		return false, nil
	}
	_, list, err := uninstallList(prefs)
	if err != nil {
		return false, err
	}
	for _, id := range list {
		if id == extensionID {
			return true, nil
		}
	}
	return false, nil
}

// RemoveExternalUninstall 在宿主退出后移除单个 ID，并返回本次写入的恢复函数
// 注: 现场 extensions.external_uninstalls 含商店 ID 时，写注册表后宿主也不会重新解包
func RemoveExternalUninstall(root, extensionID string) (restore func() error, err error) {
	if err := validatePrefsPath(root, extensionID); err != nil {
		return nil, err
	}
	path := filepath.Join(root, prefsName)
	original, prefs, err := readPrefs(path)
	if err != nil || prefs == nil {
		return nil, err
	}
	ext, list, err := uninstallList(prefs)
	if err != nil {
		return nil, err
	}
	next := make([]string, 0, len(list))
	for _, id := range list {
		if id != extensionID {
			next = append(next, id)
		}
	}
	if len(next) == len(list) {
		return nil, nil
	}
	if len(next) == 0 {
		delete(ext, "external_uninstalls")
	} else {
		encoded, err := json.Marshal(next)
		if err != nil {
			return nil, err
		}
		ext["external_uninstalls"] = encoded
	}
	encoded, err := json.Marshal(ext)
	if err != nil {
		return nil, err
	}
	prefs["extensions"] = encoded
	replacement, err := json.Marshal(prefs)
	if err != nil {
		return nil, err
	}
	if err := replacePrefs(path, original, replacement); err != nil {
		return nil, err
	}
	return func() error { return replacePrefs(path, replacement, original) }, nil
}

func replacePrefs(path string, expected, replacement []byte) (err error) {
	temp, err := os.CreateTemp(filepath.Dir(path), "Preferences-*.tmp")
	if err != nil {
		return fmt.Errorf("创建 Preferences 临时文件失败：%w", err)
	}
	defer func() {
		if err != nil {
			if removeErr := os.Remove(temp.Name()); removeErr != nil && !os.IsNotExist(removeErr) {
				err = errors.Join(err, fmt.Errorf("清理 Preferences 临时文件失败：%w", removeErr))
			}
		}
	}()
	_, writeErr := temp.Write(replacement)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return fmt.Errorf("写入 Preferences 临时文件失败：%w", err)
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("复核 Preferences 失败：%w", err)
	}
	if !bytes.Equal(current, expected) {
		return fmt.Errorf("Preferences 自读取后已变化，请关闭对应宿主后重试")
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("替换 Preferences 失败：%w", err)
	}
	return nil
}
