import { INSTALLER_VERSION } from "./installer-version.js";

export const HELP_FAQ_URL = "https://www.sucaijun.com/1075.html";
export const HELP_EXTENSIONS_PAGE_URL = "https://www.sucaijun.com/1079.html";
export const HELP_INSTALLER_DOWNLOAD_URL = "https://www.sucaijun.com/1072.html";
export const MANUAL_EXTENSIONS_GUIDE_URL = "https://www.sucaijun.com/1117.html";

export const MANUAL_EXTENSIONS_HINT = `打开扩展管理页面失败，请手动打开扩展管理页面，启用扩展程序。
操作步骤：
1.打开steam商店
2.按Ctrl键+鼠标左键点击任意链接
3.在打开的弹窗页面的地址栏输入：chrome://extensions/
4.启用 Steam Buff 程序
官网教程入口：`;

export const CEF_FAILURE_HINT = "若 Steam 已经打开，请从 Steam 菜单完全退出，再点击「重试检测」。";

export function installerVersionOf(status) {
  return status?.app_version || INSTALLER_VERSION;
}

export function installerUpdateAvailable(status) {
  return Boolean(status?.app_update_available);
}

export function installerUpdateURL(status) {
  return status?.app_update_url || HELP_INSTALLER_DOWNLOAD_URL;
}

export const steamFlowSteps = [
  { id: "check", label: "检查版本" },
  { id: "download", label: "下载扩展包" },
  { id: "install", label: "安装至 Steam" },
  { id: "developer", label: "启动 Steam 并连接 CEF" },
  { id: "open", label: "打开扩展页" },
  { id: "enable", label: "启用扩展" },
];

const stepStages = {
  check: ["checking_version", "not_installed", "outdated", "latest", "idle"],
  download: ["downloading"],
  install: ["checking_cef_port", "checking_registration", "closing_steam", "installing", "installed"],
  developer: ["launching_debug", "waiting_cef", "restarting_steam", "waiting_main_window", "main_window_timeout"],
  open: ["opening_extensions", "checking_developer_mode"],
  enable: ["waiting_for_extension", "waiting_for_enable", "completed"],
};

const manualHintStepIds = new Set(["open", "enable"]);

const activeStages = new Set([
  "checking_version",
  "downloading",
  "checking_cef_port",
  "checking_registration",
  "closing_steam",
  "installing",
  "installed",
  "checking_developer_mode",
  "launching_debug",
  "waiting_cef",
  "restarting_steam",
  "waiting_main_window",
  "opening_extensions",
  "waiting_for_extension",
  "waiting_for_enable",
]);

export function isSteamActive(stage) {
  return activeStages.has(stage);
}

export function withLocalVersion(text, version) {
  return version ? `${text}(${version})` : text;
}

export function steamStageChipLabel(stage) {
  return {
    idle: "正在准备",
    checking_version: "正在检查扩展版本信息...",
    not_installed: "当前未安装 Steam Buff",
    outdated: "当前扩展不是最新版",
    latest: "当前扩展已是最新版",
    downloading: "正在下载扩展包...",
    checking_cef_port: "正在检查 Steam 调试端口...",
    checking_registration: "正在检查登记来源和 Steam 配置...",
    closing_steam: "正在等待 Steam 退出...",
    installing: "正在安装至 Steam...",
    installed: "已注册，等待 Steam 加载...",
    checking_developer_mode: "正在检查扩展管理页...",
    launching_debug: "正在启动 Steam...",
    waiting_cef: "正在等待 Steam CEF...",
    restarting_steam: "正在重启 Steam...",
    waiting_main_window: "正在等待 Steam 主窗口出现...",
    main_window_timeout: "仍未检测到 Steam 主窗口",
    opening_extensions: "正在打开管理扩展程序页面...",
    waiting_for_extension: "等待 Steam 载入扩展",
    waiting_for_enable: "等待启用 Steam Buff",
    completed: "安装成功",
    failed: "安装失败",
  }[stage] || stage;
}

export function steamStageLabel(stage, version) {
  if (stage === "latest") return withLocalVersion("本地当前扩展已是最新版", version);
  if (stage === "outdated") return withLocalVersion("当前扩展不是最新版", version);
  return steamStageChipLabel(stage);
}

/** 确认页按实际连接能力选择主操作，失败页始终按当前任务的续检资格处理。 */
export function steamPrimaryAction(stage, retryKind, canRestart, checked) {
  if (checked?.can_enable && (stage !== "outdated" || checked.registration?.conflict)) {
    const enabled = checked.extension?.state_code === "installed";
    return { kind: "enable", label: enabled ? "确认启用状态" : "前往启用", loading: false };
  }
  if (checked?.registration?.conflict) return { kind: "recheck", label: "重新检查", loading: false };
  switch (stage) {
    case "not_installed":
      return { kind: "install", label: "开始安装", loading: false };
    case "outdated":
      return { kind: "update", label: "开始更新", loading: false };
    case "latest":
      return { kind: "reinstall", label: "修复登记并重启", loading: false };
    case "completed":
      return { kind: "none", label: "完成", loading: false };
    case "failed":
      if (retryKind === "status") return { kind: "read-status", label: "重新读取状态", loading: false };
      if (retryKind === "resume") return { kind: "resume", label: canRestart ? "继续检测" : "重试检测", loading: false };
      if (retryKind === "repair") return { kind: "repair", label: "修复安装", loading: false };
      return retryKind === "retry"
        ? { kind: "retry", label: "重试", loading: false }
        : { kind: "recheck", label: "重新检查", loading: false };
    case "checking_version":
    case "idle":
      return { kind: "busy", label: "正在检查扩展版本信息...", loading: true };
    case "downloading":
      return { kind: "busy", label: "正在下载扩展包...", loading: true };
    case "closing_steam":
    case "checking_cef_port":
    case "checking_registration":
    case "launching_debug":
    case "waiting_cef":
    case "waiting_for_extension":
      return { kind: "busy", label: steamStageChipLabel(stage), loading: true };
    case "installing":
    case "installed":
      return { kind: "busy", label: "正在安装至 Steam...", loading: true };
    case "checking_developer_mode":
      return { kind: "busy", label: "正在检查 Steam 开发者模式...", loading: true };
    case "restarting_steam":
      return { kind: "busy", label: "正在重启 Steam...", loading: true };
    case "waiting_main_window":
      return { kind: "busy", label: "正在等待 Steam 主窗口出现...", loading: true };
    case "main_window_timeout":
      return { kind: "resume", label: "继续等待", loading: false };
    case "opening_extensions":
      return { kind: "busy", label: "正在打开管理扩展程序页面...", loading: true };
    case "waiting_for_enable":
      return { kind: "busy", label: "等待启用 Steam Buff", loading: true };
    default:
      return { kind: "busy", label: "正在处理...", loading: true };
  }
}

export function steamStepStatus(stage, stepId, failedStage) {
  const order = steamFlowSteps.map((step) => step.id);
  const index = order.indexOf(stepId);
  const current = currentStepIndex(stage === "failed" ? (failedStage || stage) : stage);
  if (stage === "failed") {
    return index === Math.max(current, 0) ? "failed" : index < current ? "completed" : "pending";
  }
  if (stage === "completed" || stage === "latest" && stepId === "check") {
    if (stage === "completed") return "completed";
    return stepId === "check" ? "completed" : "pending";
  }
  if (index < current) return "completed";
  if (index === current) return "current";
  return "pending";
}

// CEF 已建立后，扩展管理页或启用步骤失败才提供手动打开页面的步骤
export function showsManualExtensionsHint(stage, failedStage) {
  if (stage !== "failed" || typeof failedStage !== "string" || failedStage === "" || failedStage === "completed") {
    return false;
  }
  return steamFlowSteps.some((step) => manualHintStepIds.has(step.id) && stepStages[step.id].includes(failedStage));
}

// 已知可从对应阶段手动继续的场景才显示补充指引
export function installFailureGuide({ step, stage, failedStage, canRestart }) {
  if (step !== "steam-run" || stage !== "failed") return { kind: "", text: "" };
  if (failedStage === "waiting_cef" && !canRestart) {
    return { kind: "text", text: CEF_FAILURE_HINT };
  }
  if (showsManualExtensionsHint(stage, failedStage)) {
    return { kind: "extensions", text: "" };
  }
  return { kind: "", text: "" };
}

export function steamCEFLabel(state) {
  switch (state) {
    case "not_listening": return "调试端口未监听";
    case "listening": return "Steam 调试端口已监听";
    case "targets": return "已读取 Steam 调试目标";
    case "websocket": return "已连接管理页 WebSocket";
    case "management": return "扩展管理页可用";
    default: return "尚未确认";
  }
}

function currentStepIndex(stage) {
  if (stage === "completed") return steamFlowSteps.length;
  if (stage === "latest") return 0;
  for (let i = 0; i < steamFlowSteps.length; i += 1) {
    if (stepStages[steamFlowSteps[i].id].includes(stage)) return i;
  }
  return 0;
}
