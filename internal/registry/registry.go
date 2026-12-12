package registry

import (
	"context"
	"fmt"
	"sync"

	"steam-buff-extension-installer/internal/model"
)

// InstallLocker 保证同一用户的多个安装器实例串行修改同一个外部扩展项
type InstallLocker interface {
	LockInstall(context.Context, model.Target, string) (unlock func() error, err error)
}

// WriteAccessChecker 在退出宿主前只读核对写入所需的权限，不创建键
type WriteAccessChecker interface {
	CheckWriteAccess(context.Context, model.Target, string) error
}

// BrowserRegistrationReader 提供浏览器外部扩展登记的只读诊断
type BrowserRegistrationReader interface {
	ReadBrowserRegistration(context.Context, model.Target, string) (*model.BrowserRegistrationStatus, error)
}

type Memory struct {
	mu      sync.Mutex
	entries map[model.Target]map[string]model.RegistryEntry
}

func NewMemory() *Memory {
	return &Memory{entries: make(map[model.Target]map[string]model.RegistryEntry)}
}

func (m *Memory) Read(_ context.Context, target model.Target, extensionID string) (model.RegistryEntry, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	values := m.entries[target]
	entry, ok := values[extensionID]
	return entry, ok, nil
}

func (m *Memory) Write(_ context.Context, target model.Target, extensionID string, entry model.RegistryEntry) error {
	if entry.Path == "" || entry.Version == "" || extensionID == "" {
		return fmt.Errorf("注册表值不能为空")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[target] == nil {
		m.entries[target] = make(map[string]model.RegistryEntry)
	}
	m.entries[target][extensionID] = entry
	return nil
}

func (m *Memory) Restore(_ context.Context, target model.Target, extensionID string, previous model.RegistryEntry, existed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !existed {
		delete(m.entries[target], extensionID)
		return nil
	}
	if m.entries[target] == nil {
		m.entries[target] = make(map[string]model.RegistryEntry)
	}
	m.entries[target][extensionID] = previous
	return nil
}
