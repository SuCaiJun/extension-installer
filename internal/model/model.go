package model

import "context"

type Target string

const (
	TargetChrome      Target = "chrome"
	TargetEdge        Target = "edge"
	TargetSteam       Target = "steam"
	ChromeExtensionID        = "ekaicaobihplkkhhkcpommlnijmkinjm"
	EdgeExtensionID          = "pimeldjpjjcnbdkljfimlbandbahpgjn"
)

func (t Target) Valid() bool {
	return t == TargetChrome || t == TargetEdge || t == TargetSteam
}

// RegistryCompleteMessage 返回注册成功后写入安装结果的说明
func RegistryCompleteMessage(t Target) string {
	switch t {
	case TargetChrome:
		return "已注册，请启动或重启 Chrome 后确认扩展"
	case TargetEdge:
		return "已注册，请启动或重启 Edge 后确认扩展"
	case TargetSteam:
		return "外部扩展注册完成，下一步启动调试 Steam"
	default:
		return "注册完成"
	}
}

type ReleaseEntry struct {
	Version       string `json:"version"`
	ExtensionID   string `json:"extension_id"`
	PackageKind   string `json:"package_kind"`
	PackageTarget string `json:"package_target,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	Size          int64  `json:"size,omitempty"`
	Download      string `json:"download,omitempty"`
}

type ReleaseManifest struct {
	SchemaVersion int                     `json:"schema_version"`
	PublishedAt   string                  `json:"published_at"`
	Latest        map[Target]ReleaseEntry `json:"latest"`
}

type InstallerRelease struct {
	Version  string `json:"version"`
	Download string `json:"download"`
}

type InstallerUpdate struct {
	Version   string `json:"version"`
	Download  string `json:"download"`
	Available bool   `json:"available"`
}

type RegistryEntry struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	// 原始项可能因旧版部分写入而缺少值，回滚时还原缺失状态和原来的字符串类型
	PathMissing    bool   `json:"-"`
	VersionMissing bool   `json:"-"`
	PathType       uint32 `json:"-"`
	VersionType    uint32 `json:"-"`
	UpdateURLOnly  bool   `json:"-"`
	HasUpdateURL   bool   `json:"-"`
}

type HostState string

const (
	HostUnregistered HostState = "unregistered"
	HostRegistered   HostState = "registered"
	HostUpdateURL    HostState = "update_url"
	HostCheckFailed  HostState = "check_failed"
)

type BrowserExtensionState string

const (
	BrowserUnknown      BrowserExtensionState = "unknown"
	BrowserNotInstalled BrowserExtensionState = "not_installed"
	BrowserRegistered   BrowserExtensionState = "registered"
	BrowserNotLoaded    BrowserExtensionState = "not_loaded"
	BrowserDamaged      BrowserExtensionState = "damaged"
	BrowserUninstalled  BrowserExtensionState = "uninstalled"
	BrowserPending      BrowserExtensionState = "pending_enable"
	BrowserDisabled     BrowserExtensionState = "disabled"
	BrowserInstalled    BrowserExtensionState = "installed"
	BrowserCheckFailed  BrowserExtensionState = "check_failed"
)

// BrowserExtensionStatus 表示 Chrome、Edge 或 Steam 保存的状态，版本关系与启用状态相互独立
type BrowserExtensionStatus struct {
	StateCode         BrowserExtensionState `json:"state_code"`
	Version           string                `json:"version,omitempty"`
	VersionComparison *int                  `json:"version_comparison,omitempty"`
	Profile           string                `json:"profile,omitempty"`
	Message           string                `json:"message,omitempty"`
}

// Installed 表示配置中存在可核对版本和开关的记录，尚未得到运行时的启用回执
func (s BrowserExtensionStatus) Installed() bool {
	return s.Version != "" && (s.StateCode == BrowserInstalled || s.StateCode == BrowserPending || s.StateCode == BrowserDisabled)
}

// BrowserRegistrationStatus 记录浏览器外部扩展登记的只读诊断
type BrowserRegistrationStatus struct {
	Conflict string `json:"conflict,omitempty"`
	Source   string `json:"source,omitempty"`
	Mode     string `json:"mode,omitempty"`
	Version  string `json:"version,omitempty"`
	Message  string `json:"message,omitempty"`
}

type HostStatus struct {
	Target            Target                     `json:"target"`
	State             string                     `json:"state"`
	StateCode         HostState                  `json:"state_code"`
	Version           string                     `json:"version,omitempty"`
	VersionComparison *int                       `json:"version_comparison,omitempty"`
	Registered        bool                       `json:"registered"`
	Running           bool                       `json:"running"`
	NeedsRestart      bool                       `json:"needs_restart"`
	Enabled           *bool                      `json:"enabled,omitempty"`
	Message           string                     `json:"message,omitempty"`
	UninstallBlocked  bool                       `json:"uninstall_blocked,omitempty"`
	Extension         *BrowserExtensionStatus    `json:"extension,omitempty"`
	Registration      *BrowserRegistrationStatus `json:"registration,omitempty"`
}

type StatusSnapshot struct {
	Manifest           *ReleaseManifest `json:"manifest,omitempty"`
	Hosts              []HostStatus     `json:"hosts"`
	Steam              SteamStatus      `json:"steam"`
	AppVersion         string           `json:"app_version"`
	LatestAppVersion   string           `json:"latest_app_version,omitempty"`
	AppUpdateURL       string           `json:"app_update_url,omitempty"`
	AppUpdateAvailable bool             `json:"app_update_available,omitempty"`
	AppUpdateError     string           `json:"app_update_error,omitempty"`
}

type SteamStage string

const (
	SteamIdle                 SteamStage = "idle"
	SteamWaitingForExit       SteamStage = "waiting_for_exit"
	SteamRegistered           SteamStage = "registered"
	SteamLaunchingDebug       SteamStage = "launching_debug"
	SteamCEFConnected         SteamStage = "cef_connected"
	SteamExtensionsOpened     SteamStage = "extensions_opened"
	SteamWaitingForEnable     SteamStage = "waiting_for_enable"
	SteamEnabled              SteamStage = "enabled"
	SteamWaitingForRestart    SteamStage = "waiting_for_restart"
	SteamRestarted            SteamStage = "restarted"
	SteamCheckingVersion      SteamStage = "checking_version"
	SteamNotInstalled         SteamStage = "not_installed"
	SteamOutdated             SteamStage = "outdated"
	SteamLatest               SteamStage = "latest"
	SteamDownloading          SteamStage = "downloading"
	SteamCheckingCEFPort      SteamStage = "checking_cef_port"
	SteamCheckingRegistration SteamStage = "checking_registration"
	SteamClosing              SteamStage = "closing_steam"
	SteamInstalling           SteamStage = "installing"
	SteamInstalled            SteamStage = "installed"
	SteamCheckingDevMode      SteamStage = "checking_developer_mode"
	SteamRestarting           SteamStage = "restarting_steam"
	SteamWaitingCEF           SteamStage = "waiting_cef"
	SteamWaitingMainWindow    SteamStage = "waiting_main_window"
	SteamMainWindowTimeout    SteamStage = "main_window_timeout"
	SteamOpeningExtensions    SteamStage = "opening_extensions"
	SteamWaitingExtension     SteamStage = "waiting_for_extension"
	SteamCompleted            SteamStage = "completed"
	SteamFailed               SteamStage = "failed"
)

const (
	RetryRecheck = "recheck"
	RetryInstall = "retry"
	RetryRepair  = "repair"
	RetryResume  = "resume"
)

type CEFState string

const (
	CEFNotListening CEFState = "not_listening"
	CEFListening    CEFState = "listening"
	CEFTargets      CEFState = "targets"
	CEFWebSocket    CEFState = "websocket"
	CEFManagement   CEFState = "management"
)

type SteamStatus struct {
	Extension        *BrowserExtensionStatus    `json:"extension,omitempty"`
	Registration     *BrowserRegistrationStatus `json:"registration,omitempty"`
	CanEnable        bool                       `json:"can_enable,omitempty"`
	Direct           bool                       `json:"direct,omitempty"`
	CanRestore       bool                       `json:"can_restore,omitempty"`
	RestoreRequested bool                       `json:"restore_requested,omitempty"`
	ObservedVersion  string                     `json:"observed_version,omitempty"`
	Stage            SteamStage                 `json:"stage"`
	Running          bool                       `json:"running"`
	RunningKnown     bool                       `json:"running_known,omitempty"`
	CEFConnected     bool                       `json:"cef_connected"`
	CEFState         CEFState                   `json:"cef_state,omitempty"`
	CanRestart       bool                       `json:"can_restart,omitempty"`
	InstallPath      string                     `json:"install_path,omitempty"`
	TargetID         string                     `json:"target_id,omitempty"`
	Version          string                     `json:"version,omitempty"`
	CloudVersion     string                     `json:"cloud_version,omitempty"`
	ExtensionID      string                     `json:"extension_id,omitempty"`
	Enabled          *bool                      `json:"enabled,omitempty"`
	DeveloperMode    *bool                      `json:"developer_mode,omitempty"`
	ClosedSteam      bool                       `json:"closed_steam,omitempty"`
	StartedDebug     bool                       `json:"started_debug,omitempty"`
	Progress         float64                    `json:"progress,omitempty"`
	RetryKind        string                     `json:"retry_kind,omitempty"`
	FailedStage      SteamStage                 `json:"failed_stage,omitempty"`
	Message          string                     `json:"message,omitempty"`
	Error            string                     `json:"error,omitempty"`
}

type InstallRequest struct {
	OperationID       string            `json:"operation_id,omitempty"`
	Targets           []Target          `json:"targets"`
	CloseTargets      []Target          `json:"close_targets,omitempty"`
	ForceCloseTargets []Target          `json:"force_close_targets,omitempty"`
	BrowserProfiles   map[Target]string `json:"browser_profiles,omitempty"`
}

// PrepareRegistration 在注册事务内执行宿主准备，并返回仅恢复本次写入的操作
type PrepareRegistration func(context.Context) (restore func() error, err error)

type TargetResult struct {
	NeedsForceClose bool   `json:"needs_force_close,omitempty"`
	Target          Target `json:"target"`
	Success         bool   `json:"success"`
	State           string `json:"state"`
	Version         string `json:"version,omitempty"`
	Message         string `json:"message,omitempty"`
}

type OperationStatus struct {
	ID       string         `json:"id"`
	Running  bool           `json:"running"`
	Stage    string         `json:"stage"`
	Progress float64        `json:"progress"`
	Results  []TargetResult `json:"results,omitempty"`
	Error    string         `json:"error,omitempty"`
}

type Registry interface {
	Read(ctx context.Context, target Target, extensionID string) (RegistryEntry, bool, error)
	Write(ctx context.Context, target Target, extensionID string, entry RegistryEntry) error
	Restore(ctx context.Context, target Target, extensionID string, previous RegistryEntry, existed bool) error
}
