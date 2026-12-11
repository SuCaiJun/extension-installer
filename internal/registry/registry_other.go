//go:build !windows

package registry

import (
	"context"
	"fmt"

	"steam-buff-extension-installer/internal/model"
)

type Unsupported struct{}

func NewWindows() *Unsupported { return &Unsupported{} }
func (*Unsupported) Read(context.Context, model.Target, string) (model.RegistryEntry, bool, error) {
	return model.RegistryEntry{}, false, fmt.Errorf("扩展安装器只支持 Windows")
}
func (*Unsupported) Write(context.Context, model.Target, string, model.RegistryEntry) error {
	return fmt.Errorf("扩展安装器只支持 Windows")
}
func (*Unsupported) Restore(context.Context, model.Target, string, model.RegistryEntry, bool) error {
	return fmt.Errorf("扩展安装器只支持 Windows")
}
