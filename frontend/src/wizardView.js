import { isSteamActive, steamStageChipLabel } from "./steamView.js";

const browserLabels = { chrome: "Chrome", edge: "Edge" };
const browserExtensionPages = { chrome: "chrome://extensions", edge: "edge://extensions" };

function hostList(status) {
  return status?.hosts || [];
}

export function hostFor(status, target) {
  return hostList(status).find(host => host.target === target);
}

export function browserRegistrationView(host) {
  const registration = host?.registration;
  if (!registration) return null;
  if (registration.source === "both") {
    return { label: "机器级和用户级均有登记", notice: "Edge 有两条登记，请以浏览器实际加载的版本为准。" };
  }
  if (!registration.source) return { notice: registration.message };

  const machine = registration.source === "machine";
  const scope = machine ? "机器级（HKLM）" : "当前用户（HKCU）";
  const messages = [];
  if (machine) {
    messages.push(host.target === "chrome" ? "Chrome 优先读取机器级登记。" : "检测到 Edge 的机器级登记。");
  }
  if (registration.message) {
    messages.push(registration.message);
  } else if (registration.mode === "update_url") {
    messages.push(host.target === "chrome"
      ? "该登记使用更新地址，浏览器会尝试联网取包。"
      : "该登记含更新地址，可到 Edge 扩展页核对加载结果。");
  } else if (registration.mode === "incomplete") {
    messages.push("该登记缺少 CRX 路径或版本。");
  }
  const mode = registration.mode === "update_url" ? "更新地址" : registration.version || "本地 CRX";
  return { label: `${scope} · ${mode}`, notice: messages.join(" ") };
}

export function steamCardBadge(stage) {
  if (stage === "latest") return { label: "已是最新", tone: "ok" };
  if (stage === "outdated") return { label: "可更新", tone: "accent" };
  if (stage === "not_installed") return { label: "未安装", tone: "muted" };
  if (stage === "failed") return { label: "失败", tone: "error" };
  if (stage === "completed") return { label: "安装成功", tone: "ok" };
  if (stage === "checking_version" || stage === "idle") return { label: "检查中", tone: "muted" };
  if (isSteamActive(stage)) return { label: "安装中", tone: "accent" };
  return { label: steamStageChipLabel(stage), tone: "muted" };
}

export function browserExtensionBadge(extension, check) {
  switch (extension?.state_code) {
    case "check_failed":
      return { label: "检测失败", tone: "error" };
    case "installed":
      return { label: "已安装", tone: "ok" };
    case "pending_enable":
      return { label: "待启用", tone: "accent" };
    case "disabled":
      return { label: "已停用", tone: "muted" };
    case "uninstalled":
      return { label: "已卸载", tone: "muted" };
    case "not_installed":
      return { label: "未安装", tone: "muted" };
    default:
      if (check === "checking") return { label: "检查中", tone: "muted" };
      return { label: "状态待确认", tone: "muted" };
  }
}

// 注册结果与浏览器状态各有来源，完成页优先展示浏览器已保存的结果
export function browserResultSummary(result, extension, check) {
  if (!result.success) {
    return { label: "注册失败", tone: "error", detail: result.message || result.state };
  }
  if (!check) {
    return { label: "已注册", tone: "muted", detail: result.version ? "注册版本 " + result.version : "" };
  }

  const name = browserLabels[result.target];
  const page = browserExtensionPages[result.target];
  const badge = browserExtensionBadge(extension, check);
  const version = extension?.version;
  const state = extension?.state_code;
  const summary = { ...badge, version, detail: "" };
  if (state === "check_failed") return { ...summary, detail: extension.message };
  if (check === "failed" || (check === "checking" && !extension)) return summary;

  const registered = result.version ? `已注册 ${result.version}。` : "";
  if (state === "uninstalled") {
    const profile = extension.profile ? `配置「${extension.profile}」` : "此浏览器配置";
    return { ...summary, detail: `${profile}保留了卸载记录。请在该配置中手动重新安装。` };
  }
  if (state === "not_installed") {
    return { ...summary, detail: `${registered}请在 ${page} 查看。重启后仍未出现，表示浏览器尚未采用本次注册。` };
  }
  if (!version) {
    return { ...summary, detail: `${registered}启动 ${name} 后重新检查。` };
  }
  // 安装会重新获取发布清单，结果必须使用本次实际注册的版本
  if (result.version && result.version !== version) {
    const current = state === "installed" ? { label: "已安装其他版本", tone: "muted" } : badge;
    return { ...current, version, detail: `${registered}请在 ${page} 核对版本后重新检查。` };
  }
  if (state === "pending_enable") {
    const confirm = result.target === "edge" ? "，弹出提示时点「打开扩展」。" : "。";
    return { ...summary, detail: `请在 ${page} 启用 Steam Buff${confirm}` };
  }
  if (state === "disabled") return { ...summary, detail: `可在 ${page} 查看并启用扩展。` };
  return summary;
}

export function browserCategorySummary(status) {
  if (status?.error) return { label: "检测失败", tone: "error", registered: null, detail: status.error };
  const hosts = hostList(status);
  if (!hosts.length) return { label: "未检测", tone: "muted", registered: null };
  const registered = hosts.filter(host => host.state_code === "registered" || host.state_code === "update_url");
  const failed = hosts.filter(host => host.state_code === "check_failed");
  if (failed.length) {
    return {
      label: failed.map(host => browserLabels[host.target]).join("、") + " 检测失败",
      tone: "error",
      registered: registered.length,
      detail: failed.map(host => `${browserLabels[host.target]}：${host.message}`).join("\n"),
    };
  }
  if (!registered.length) return { label: "未注册", tone: "muted", registered: 0 };
  if (registered.every(host => host.state_code === "update_url")) {
    return { label: "已登记更新地址", tone: "muted", registered: registered.length };
  }
  if (registered.some(host => host.version_comparison < 0)) {
    return { label: "注册项可更新", tone: "accent", registered: registered.length };
  }
  return { label: "已注册，待确认", tone: "muted", registered: registered.length };
}

export function browserInstallLabel(targets, status, isOperating) {
  if (isOperating) return "正在安装";
  const allInstalledAtLatest = targets.length > 0 && targets.every(target => {
    const installed = hostFor(status, target)?.extension;
    return installed?.state_code === "installed" && installed.version_comparison === 0;
  });
  return allInstalledAtLatest ? "重新安装所选" : "安装所选";
}

export function browsersNeedingClose(targets, status) {
  return targets.filter(target => {
    const host = hostFor(status, target);
    return host?.uninstall_blocked && host.running;
  });
}

export function browserClosePrompt(targets, profiles) {
  const list = targets.map(target => {
    const name = browserLabels[target];
    return profiles?.[target] ? `${name}（配置「${profiles[target]}」）` : name;
  }).join("、");
  return {
    title: "需要关闭浏览器",
    body: `检测到 ${list} 曾卸载过 Steam Buff，需关闭后才能重新安装。未保存的网页内容可能丢失。`,
    confirmLabel: "关闭并继续",
    cancelLabel: "取消",
  };
}

export function latestVersionOf(latest, target) {
  return latest?.[target]?.version || "";
}

export function wizardBackStep(step) {
  if (step === "steam-run") return "steam-confirm";
  if (step === "browser-run") return "browser-confirm";
  return "choose";
}

export function finishShouldCelebrate(category, steam) {
  return category === "steam" && steam?.stage === "completed";
}

export function finishSummaryRows(steam) {
  const rows = [
    { label: "安装目标", value: "Steam 客户端" },
    { label: "当前版本", value: steam.version || "--" },
  ];
  if (steam.install_path) rows.push({ label: "Steam 目录", value: steam.install_path });
  return rows;
}
