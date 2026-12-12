import React, { useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { Check, Info, Loader2, Minus, RefreshCw, Square, X } from "lucide-react";
import { App as api } from "../bindings/steam-buff-extension-installer/index.js";
import { runWithProgress } from "./operation.js";
import { isSteamActive, steamCEFLabel, steamFlowSteps, steamPrimaryAction, steamStageLabel, steamStepStatus, HELP_FAQ_URL, HELP_EXTENSIONS_PAGE_URL, MANUAL_EXTENSIONS_GUIDE_URL, MANUAL_EXTENSIONS_HINT, installFailureGuide, installerUpdateAvailable, installerUpdateURL, installerVersionOf } from "./steamView.js";
import {
  browserCategorySummary,
  browserClosePrompt,
  browserRegistrationView,
  browserInstallLabel,
  browsersNeedingClose,
  finishShouldCelebrate,
  finishSummaryRows,
  browserExtensionBadge,
  browserResultSummary,
  hostFor,
  latestVersionOf,
  steamCardBadge,
  wizardBackStep,
} from "./wizardView.js";
import { startCelebration, stopCelebration } from "./celebration.js";
import { closeWindow, minimiseWindow, openExternalURL, toggleMaximiseWindow } from "./window.js";
import logo from "./assets/icon.png";
import steamMark from "./assets/steam.svg";
import chromeMark from "./assets/chrome.svg";
import chromeColorMark from "./assets/chrome-color.svg";
import edgeMark from "./assets/edge.svg";
import enableGuide from "./assets/enable-guide.png";
import "./style.css";

const targetMeta = {
  chrome: { label: "Google Chrome", mark: chromeColorMark },
  edge: { label: "Microsoft Edge", mark: edgeMark },
};

function App() {
  const [step, setStep] = useState("choose");
  const [category, setCategory] = useState("steam");
  const [targets, setTargets] = useState(["chrome", "edge"]);
  const [manifest, setManifest] = useState(null);
  const [installerStatus, setInstallerStatus] = useState(null);
  const [checkingInstaller, setCheckingInstaller] = useState(false);
  const [browserOverview, setBrowserOverview] = useState(null);
  const [browserStatus, setBrowserStatus] = useState(null);
  const [operationProfiles, setOperationProfiles] = useState(null);
  const [operation, setOperation] = useState({ stage: "空闲", running: false, progress: 0, results: [] });
  const [steam, setSteam] = useState({ stage: "idle" });
  const [busy, setBusy] = useState(false);
  const [releaseError, setReleaseError] = useState("");
  const [windowError, setWindowError] = useState("");
  const [browserError, setBrowserError] = useState("");
  const [browserNotice, setBrowserNotice] = useState("");
  const [browserCheck, setBrowserCheck] = useState("idle");
  const [steamNotice, setSteamNotice] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [refreshNote, setRefreshNote] = useState("");
  const [refreshTone, setRefreshTone] = useState("");
  const [closePrompt, setClosePrompt] = useState(null);
  const steamRequest = useRef(0);
  const browserRequest = useRef(0);
  const latest = manifest?.latest || {};
  const localBrowsers = browserStatus?.manifest === manifest ? browserStatus : null;
  const steamStage = steam.stage || "idle";
  const releaseUnavailable = !manifest && Boolean(releaseError);
  const steamVersion = releaseUnavailable ? { ...steam, stage: "failed" } : steam;
  const showSteamVersion = category === "steam" && (step === "choose" || step === "steam-confirm");
  const browserFinish = step === "finish" && category === "browsers";
  const showBrowserStatus = step === "browser-confirm" || browserFinish;
  const operationResults = operation.results || [];
  const timedOut = operationResults.filter(result => result.needs_force_close).map(result => result.target);
  const steamPaused = step === "steam-run" && steamStage === "main_window_timeout" && !busy;
  const canRestartCEF = steamStage === "failed" && steam.retry_kind === "resume" && steam.can_restart === true;
  const appVersion = installerVersionOf(installerStatus);
  const appUpdateAvailable = installerUpdateAvailable(installerStatus);

  const checkSteamVersion = async (snapshot, request) => {
    setSteam({ stage: "checking_version" });
    try {
      const next = snapshot ? await api.CheckSteamVersion(snapshot) : await api.GetSteamActivationStatus();
      if (steamRequest.current === request) setSteam(next);
      return next;
    } catch (error) {
      if (steamRequest.current === request) {
        setSteam({ stage: "failed", failed_stage: "checking_version", retry_kind: "recheck", error: messageFor(error) });
      }
      return null;
    }
  };

  useEffect(() => {
    if (!showSteamVersion || (!manifest && !releaseUnavailable)) return undefined;
    const request = ++steamRequest.current;
    void checkSteamVersion(manifest, request);
    return () => { if (steamRequest.current === request) steamRequest.current++; };
  }, [showSteamVersion, manifest, releaseUnavailable]);

  useEffect(() => {
    if (step !== "choose" || !manifest) return undefined;
    let active = true;
    setBrowserOverview(null);
    const readOverview = async () => {
      try {
        const hosts = await api.GetBrowserStatus(manifest);
        if (active) setBrowserOverview({ manifest, hosts });
      } catch (error) {
        if (active) setBrowserOverview({ manifest, error: messageFor(error) });
      }
    };
    void readOverview();
    return () => { active = false; };
  }, [step, manifest]);

  const readFailedSteamStatus = async (message, request) => {
    try {
      const next = await api.GetSteamInstallStatus();
      if (steamRequest.current !== request) return;
      if (next.stage === "failed") {
        setSteam({ ...next, error: message || next.error });
      } else if (next.stage === "main_window_timeout" || next.stage === "completed") {
        setSteam(next);
      }
    } catch (error) {
      if (steamRequest.current === request) {
        setSteamNotice("读取 Steam 状态失败：" + messageFor(error));
      }
    }
  };

  const runSteamInstallation = async (action) => {
    steamRequest.current++;
    setBusy(true);
    setSteamNotice("");
    setStep("steam-run");
    setSteam({ stage: "checking_version" });
    try {
      const next = await runWithProgress({
        run: action, read: api.GetSteamInstallStatus, interval: 400,
        onProgress: setSteam,
        onReadError: error => setSteamNotice("读取安装进度失败：" + messageFor(error)),
      });
      setSteamNotice("");
      setSteam(next);
    } catch (error) {
      const message = messageFor(error);
      setSteamNotice("");
      setSteam(current => ({ ...current, stage: "failed", retry_kind: "status", error: message }));
      void readFailedSteamStatus(message, ++steamRequest.current);
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (step === "steam-run" && steamStage === "completed" && !busy) setStep("finish");
  }, [step, steamStage, busy]);

  const readBrowsers = async (snapshot, request, profiles) => {
    const hosts = profiles ? await api.GetBrowserStatusForProfiles(snapshot, profiles) : await api.GetBrowserStatus(snapshot);
    if (browserRequest.current === request) {
      setBrowserStatus({ manifest: snapshot, hosts });
    }
    return { hosts };
  };

  const refreshBrowserStatus = async (snapshot, request, profiles) => {
    setBrowserCheck("checking");
    try {
      await readBrowsers(snapshot, request, profiles);
      if (browserRequest.current === request) {
        setBrowserCheck("ready");
        setBrowserNotice("");
      }
    } catch (error) {
      if (browserRequest.current !== request) return;
      setBrowserStatus(null);
      setBrowserCheck("failed");
      setBrowserNotice("读取本机状态失败：" + messageFor(error));
    }
  };

  useEffect(() => {
    if (!showBrowserStatus || !manifest) return undefined;
    const request = ++browserRequest.current;
    void refreshBrowserStatus(manifest, request, browserFinish ? operationProfiles : null);
    return () => { if (browserRequest.current === request) browserRequest.current++; };
  }, [showBrowserStatus, browserFinish, manifest, operationProfiles]);

  const recheckBrowsers = () => {
    if (!manifest || browserCheck === "checking") return;
    setBrowserNotice("");
    void refreshBrowserStatus(manifest, ++browserRequest.current, browserFinish ? operationProfiles : null);
  };

  const readBrowserResult = async (id, request, combine) => {
    try {
      const detail = await api.GetOperationStatus();
      if (browserRequest.current === request && detail.id === id && !detail.running) {
        setOperation(current => combine({ ...detail, error: detail.error || current.error }));
      }
    } catch (error) {
      if (browserRequest.current === request) {
        setBrowserNotice("读取安装结果失败：" + messageFor(error));
      }
    }
  };

  const installBrowsers = async (confirmation = null) => {
    // 重试只处理未完成的目标，保留同一批次其他浏览器的结果和配置
    const previous = step === "browser-run" ? operationResults : [];
    const selected = confirmation?.targets || targets.filter(target => !previous.some(item => item.target === target && item.success));
    const kept = previous.filter(result => !selected.includes(result.target));
    const combine = next => {
      const results = [...kept, ...(next.results || [])];
      return { ...next, results, error: next.error || (kept.some(item => !item.success) ? "部分浏览器未完成注册" : "") };
    };
    if (!selected.length || !manifest || busy) return;
    const request = ++browserRequest.current;
    setBusy(true);
    setBrowserError("");
    setBrowserNotice("");
    setBrowserCheck("idle");
    let profiles = confirmation?.profiles;
    if (confirmation === null) {
      try {
        const local = await readBrowsers(manifest, request);
        profiles = Object.fromEntries(selected.flatMap(target => {
          const profile = hostFor(local, target)?.extension?.profile;
          return profile ? [[target, profile]] : [];
        }));
        const unresolved = selected.find(target => !profiles[target]);
        if (unresolved) {
          const detail = hostFor(local, unresolved)?.extension?.message;
          setBrowserError(`无法确定 ${targetMeta[unresolved].label} 的配置。${detail || "请重新检查后安装。"}`);
          setBusy(false);
          return;
        }
        const changed = selected.find(target => {
          const displayed = hostFor(localBrowsers, target)?.extension?.profile;
          return displayed && profiles[target] && displayed !== profiles[target];
        });
        if (changed) {
          setBrowserError(`${targetMeta[changed].label} 已切换为配置「${profiles[changed]}」，请核对后再安装。`);
          setBusy(false);
          return;
        }
        const needClose = browsersNeedingClose(selected, local).filter(target => !hostFor(local, target)?.registration?.conflict);
        if (needClose.length) {
          setClosePrompt({ targets: selected, closeTargets: needClose, profiles });
          setBusy(false);
          return;
        }
      } catch (error) {
        setBrowserError("读取本机状态失败：" + messageFor(error));
        setBusy(false);
        return;
      }
    }
    const id = `browser-${request}`;
    setClosePrompt(null);
    setOperationProfiles(previous.length ? { ...operationProfiles, ...profiles } : profiles);
    setStep("browser-run");
    setOperation({ id, running: true, stage: "读取发布清单", progress: 0, results: kept });
    try {
      const next = await runWithProgress({
        run: () => api.InstallOrUpdate({
          operation_id: id, targets: selected, browser_profiles: profiles,
          close_targets: confirmation?.closeTargets || [],
          force_close_targets: confirmation?.force ? confirmation.closeTargets : [],
        }),
        read: api.GetOperationStatus,
        interval: 300,
        onProgress: progress => { if (progress.id === id && progress.running) setOperation(combine(progress)); },
        onReadError: error => setBrowserNotice("读取安装进度失败：" + messageFor(error)),
      });
      const result = combine(next);
      setOperation(result);
      setBrowserNotice("");
      setBrowserError(result.error || "");
      if (!result.error) {
        setBrowserStatus(null);
        setBrowserCheck("checking");
        setStep("finish");
      }
    } catch (error) {
      const message = messageFor(error);
      setBrowserError(message);
      setBrowserNotice("");
      setOperation(current => ({ ...current, running: false, stage: "失败", error: message }));
      void readBrowserResult(id, request, combine);
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (refreshTone !== "ok") return undefined;
    const timer = window.setTimeout(() => {
      setRefreshNote("");
      setRefreshTone("");
    }, 2500);
    return () => window.clearTimeout(timer);
  }, [refreshTone, refreshNote]);

  const refreshRelease = async (initial = false) => {
    if (refreshing || busy || closePrompt) return;
    setRefreshing(true);
    setReleaseError("");
    setRefreshNote("正在刷新发布清单");
    setRefreshTone("busy");
    try {
      setManifest(await api.CheckRelease());
      setRefreshNote(initial ? "" : "发布清单已更新");
      setRefreshTone(initial ? "" : "ok");
      return true;
    } catch (error) {
      setReleaseError(messageFor(error));
      setRefreshNote("发布清单刷新失败");
      setRefreshTone("fail");
    } finally {
      setRefreshing(false);
    }
  };

  const refreshInstaller = async () => {
    if (checkingInstaller) return;
    setCheckingInstaller(true);
    try {
      setInstallerStatus(await api.CheckInstallerUpdate());
    } catch (error) {
      setInstallerStatus({ app_update_error: messageFor(error) });
    } finally {
      setCheckingInstaller(false);
    }
  };

  useEffect(() => {
    void refreshRelease(true);
    void refreshInstaller();
  }, []);

  const runUIAction = async (action, label) => {
    setWindowError("");
    try {
      await action();
    } catch (error) {
      setWindowError(`${label}失败：${messageFor(error)}`);
    }
  };

  const toggleTarget = (target) => {
    setTargets(current => current.includes(target) ? current.filter(value => value !== target) : [...current, target]);
  };

  const goNextFromChoose = () => {
    setBrowserError("");
    setStep(category === "browsers" ? "browser-confirm" : "steam-confirm");
  };

  const steamAction = step === "steam-confirm" && releaseUnavailable && !steam.can_enable
    ? { kind: "refresh-release", label: "重新读取发布清单", loading: false }
    : steamPrimaryAction(steamStage, steam.retry_kind, canRestartCEF, step === "steam-confirm" ? steam : null);
  const steamPage = step.startsWith("steam") || step === "choose" && category === "steam";
  const visibleError = steamPage ? steam.error : browserError || (step === "browser-run" && !busy ? operation.error : "");
  const failureGuide = steam.direct || steam.can_restore || steam.restore_requested || steam.retry_kind === "recheck" ? {} : installFailureGuide({ step, stage: steamStage, failedStage: steam.failed_stage, canRestart: canRestartCEF });
  const browserRunFailed = step === "browser-run" && !busy && Boolean(operation.error);
  const showBack = step === "steam-confirm" || step === "browser-confirm" || (step === "steam-run" && steamStage === "failed") || browserRunFailed;
  const celebrateFinish = step === "finish" && finishShouldCelebrate(category, steam);
  const backStep = wizardBackStep(step);
  const releaseStatus = refreshNote || (latest.chrome?.version ? `扩展最新版本 ${latest.chrome.version}` : "扩展最新版本");
  const goBack = () => {
    // 选择页和确认页共用一次 Steam 版本检查，返回选择页时继续等这次结果
    if (step === "steam-run") steamRequest.current++;
    browserRequest.current++;
    setSteamNotice("");
    setBrowserNotice("");
    setBrowserCheck("idle");
    setBrowserError("");
    setStep(backStep);
  };
  const restoreSteam = async () => {
    setBusy(true);
    setSteamNotice("");
    try {
      setSteam(await api.RestoreSteam());
      setSteamNotice("已请求正常启动 Steam。原安装操作仍未完成。");
    } catch (error) {
      setSteamNotice("恢复启动 Steam 失败：" + messageFor(error));
    } finally {
      setBusy(false);
    }
  };
  const runSteamAction = async () => {
    switch (steamAction.kind) {
      case "enable":
        await runSteamInstallation(api.EnableSteamExtension);
        break;
      case "install":
      case "update":
      case "reinstall":
      case "retry":
        await runSteamInstallation(api.InstallSteamAutomatically);
        break;
      case "repair":
        await runSteamInstallation(api.RepairSteamInstallation);
        break;
      case "refresh-release":
        await refreshRelease();
        break;
      case "resume":
        await runSteamInstallation(() => api.ResumeSteamInstallation(false));
        break;
      case "read-status":
        setSteamNotice("");
        await readFailedSteamStatus(steam.error, ++steamRequest.current);
        break;
      case "recheck": {
        setSteamNotice("");
        const request = ++steamRequest.current;
        const updated = await refreshRelease();
        if (step === "steam-run" && steamRequest.current === request && (updated || !manifest)) setStep("steam-confirm");
        break;
      }
    }
  };

  return (
    <div className="app-shell">
      <header className="titlebar" onDoubleClick={() => runUIAction(toggleMaximiseWindow, "切换窗口大小")}>
        <div className="brand-lockup">
          <img src={logo} alt="" width={20} height={20} />
          <strong>Steam Buff</strong>
          <span>扩展安装器</span>
          {appVersion ? <span className="app-version">v{appVersion}</span> : null}
          {appUpdateAvailable ? (
            <button type="button" className="update-link" onClick={(event) => { event.stopPropagation(); void runUIAction(() => openExternalURL(installerUpdateURL(installerStatus)), "打开下载页"); }}>检查到有新版本</button>
          ) : installerStatus?.app_update_error ? (
            <button type="button" className="update-link" title={installerStatus.app_update_error} aria-label={`安装器更新检查失败，点击重试。原因：${installerStatus.app_update_error}`} onClick={refreshInstaller} disabled={checkingInstaller} aria-busy={checkingInstaller || undefined}>更新检查失败</button>
          ) : null}
        </div>
        <div className="titlebar-actions" onDoubleClick={(event) => event.stopPropagation()}>
          <span className={`release-text${refreshTone ? ` ${refreshTone}` : ""}`} aria-live="polite">{releaseStatus}</span>
          <button className="icon-button" type="button" title={refreshing ? "正在刷新发布清单" : "刷新发布清单"} aria-label={refreshing ? "正在刷新发布清单" : "刷新发布清单"} aria-busy={refreshing || undefined} onClick={() => refreshRelease()} disabled={refreshing || busy || steamPaused || Boolean(closePrompt)}>
            <RefreshCw size={13} className={refreshing ? "spin" : undefined} />
          </button>
          <button className="caption-button" type="button" aria-label="最小化" title="最小化" onClick={() => runUIAction(minimiseWindow, "最小化窗口")}><Minus size={13} /></button>
          <button className="caption-button" type="button" aria-label="最大化" title="最大化" onClick={() => runUIAction(toggleMaximiseWindow, "切换窗口大小")}><Square size={11} /></button>
          <button className="caption-button close" type="button" aria-label="关闭" title="关闭" onClick={() => runUIAction(closeWindow, "关闭窗口")}><X size={14} /></button>
        </div>
      </header>

      <main className={celebrateFinish ? "content content-finish" : "content"}>
        {step === "choose" ? (
          <ChooseStep category={category} setCategory={setCategory} steam={steamVersion} latest={latest} browsers={browserOverview?.manifest === manifest ? browserOverview : null} />
        ) : null}
        {step === "steam-confirm" ? <SteamConfirm steam={steamVersion} action={steamAction.kind} /> : null}
        {step === "browser-confirm" ? (
          <BrowserConfirm latest={latest} targets={targets} toggleTarget={toggleTarget} status={localBrowsers} check={browserCheck} disabled={busy || refreshing || Boolean(closePrompt)} />
        ) : null}
        {step === "steam-run" ? <SteamRun steam={steam} isOperating={busy} canRestart={canRestartCEF} /> : null}
        {step === "browser-run" ? <BrowserRun operation={operation} results={operationResults} /> : null}
        {step === "finish" ? <FinishStep steam={steam} category={category} results={operationResults} browsers={localBrowsers} check={browserCheck} profiles={operationProfiles} /> : null}
        {visibleError ? <p className="page-note error" role="alert">{visibleError}</p> : null}
        {releaseError ? <p className="page-note error" role="alert">{releaseError}</p> : null}
        {windowError ? <p className="page-note error" role="alert">{windowError}</p> : null}
        {steamPage && steamNotice ? <p className="page-note" role="status">{steamNotice}</p> : null}
        {category === "browsers" && browserNotice ? <p className="page-note" role="status">{browserNotice}</p> : null}
        {failureGuide.kind === "extensions" ? <ManualExtensionsHint /> : null}
        {failureGuide.kind === "text" ? <p className="manual-hint">{failureGuide.text}</p> : null}
        {step === "steam-run" && steamStage === "failed" && visibleError ? <SteamDiagnostic key={visibleError} steam={steam} appVersion={appVersion} error={visibleError} /> : null}
      </main>

      {closePrompt ? (
        <CloseBrowserDialog
          targets={closePrompt.closeTargets}
          profiles={closePrompt.profiles}
          force={closePrompt.force}
          onCancel={() => setClosePrompt(null)}
          onConfirm={() => installBrowsers(closePrompt)}
        />
      ) : null}

      <footer className="commandbar">
        {showBack ? (
          <button className="secondary-button" type="button" onClick={goBack} disabled={busy || Boolean(closePrompt)}>上一步</button>
        ) : null}

        <div className="commandbar-right">
          {step !== "finish" ? (
            <button className="secondary-button" type="button" onClick={() => runUIAction(closeWindow, "关闭窗口")} disabled={Boolean(closePrompt)}>关闭</button>
          ) : null}
          {step === "choose" ? (
            <button className="primary-button" type="button" onClick={goNextFromChoose} disabled={!category}>下一步</button>
          ) : null}
          {step === "steam-confirm" && steam.can_enable && steamStage === "latest" && !steam.registration?.conflict ? (
            <button className="secondary-button" type="button" onClick={() => runSteamInstallation(api.InstallSteamAutomatically)} disabled={busy || refreshing}>修复登记并重启</button>
          ) : null}
          {step === "steam-confirm" && steam.can_enable && steamStage === "outdated" && steamAction.kind === "update" ? (
            <button className="secondary-button" type="button" onClick={() => runSteamInstallation(api.EnableSteamExtension)} disabled={busy || refreshing}>打开当前扩展</button>
          ) : null}
          {step === "steam-confirm" ? (
            <button className="primary-button" type="button" onClick={runSteamAction} disabled={busy || refreshing || steamAction.loading || steamAction.kind === "none"}>
              {steamAction.loading ? <Loader2 size={16} className="spin" /> : null}
              {steamAction.label || "开始安装"}
            </button>
          ) : null}
          {step === "browser-confirm" ? (
            <button className="primary-button" type="button" onClick={() => installBrowsers()} disabled={busy || refreshing || !manifest || !targets.length || Boolean(closePrompt)}>
              {browserInstallLabel(targets, localBrowsers, busy)}
            </button>
          ) : null}
          {step === "steam-run" && steamStage === "failed" && steam.can_restore ? (
            <button className="secondary-button" type="button" onClick={restoreSteam} disabled={busy || refreshing}>恢复启动 Steam</button>
          ) : null}
          {step === "steam-run" && canRestartCEF ? (
            <button className="secondary-button" type="button" onClick={() => runSteamInstallation(() => api.ResumeSteamInstallation(true))} disabled={busy || refreshing}>以调试模式重启 Steam</button>
          ) : null}
          {step === "steam-run" && steamStage === "failed" ? (
            <button className="primary-button" type="button" onClick={runSteamAction} disabled={busy || refreshing}>{steamAction.label || "重试"}</button>
          ) : null}
          {steamPaused ? (
            <>
              <button className="secondary-button" type="button" onClick={() => runSteamInstallation(() => api.ResumeSteamInstallation(true))}>重启 Steam</button>
              <button className="primary-button" type="button" autoFocus onClick={() => runSteamInstallation(() => api.ResumeSteamInstallation(false))}>继续等待</button>
            </>
          ) : null}
          {step === "steam-run" && steamStage !== "failed" && !steamPaused ? (
            <button className="primary-button" type="button" disabled>{steamStage === "waiting_for_enable" ? "等待启用" : (busy || isSteamActive(steamStage) ? "正在安装" : "安装完成")}</button>
          ) : null}
          {browserRunFailed && timedOut.length > 0 ? (
            <button className="secondary-button danger" type="button" disabled={refreshing || Boolean(closePrompt)}
              onClick={() => setClosePrompt({ targets: timedOut, closeTargets: timedOut, profiles: operationProfiles, force: true })}>强制退出…</button>
          ) : null}
          {browserRunFailed ? (
            <button className="primary-button" type="button" onClick={() => installBrowsers()} disabled={refreshing || Boolean(closePrompt)}>重试</button>
          ) : null}
          {step === "browser-run" && !browserRunFailed ? (
            <button className="primary-button" type="button" disabled>正在安装</button>
          ) : null}
          {step === "browser-confirm" && browserCheck === "failed" && manifest ? (
            <button className="secondary-button" type="button" onClick={recheckBrowsers} disabled={busy || refreshing || Boolean(closePrompt)}>重新读取本机状态</button>
          ) : null}
          {browserFinish ? (
            <button className="secondary-button" type="button" onClick={recheckBrowsers} disabled={!manifest || refreshing || browserCheck === "checking"}>
              {browserCheck === "checking" ? "正在检查" : "重新检查"}
            </button>
          ) : null}
          {step === "finish" ? (
            <button className="primary-button" type="button" onClick={() => runUIAction(closeWindow, "关闭窗口")}>完成</button>
          ) : null}
        </div>
      </footer>
    </div>
  );
}

function ChooseStep({ category, setCategory, steam, latest, browsers }) {
  const chromeVersion = latestVersionOf(latest, "chrome");
  const edgeVersion = latestVersionOf(latest, "edge");
  const browserVersion = chromeVersion === edgeVersion ? (chromeVersion || "--") : `Chrome ${chromeVersion || "--"} · Edge ${edgeVersion || "--"}`;
  const browserSummary = browserCategorySummary(browsers);
  const stage = steam.stage || "idle";
  const steamPath = steam.install_path || "";
  const localVersion = steam.version || "";
  const cloudVersion = steam.cloud_version || chromeVersion || "";
  const steamBadge = steamCardBadge(stage, steam.extension);
  return (
    <section>
      <h1>安装或修复 Steam Buff</h1>
      <p className="page-copy">选择 Steam 客户端或浏览器，不能同时安装。</p>
      <div className="card-grid" role="radiogroup" aria-label="安装类型">
        <button type="button" className={category === "steam" ? "choice-card selected" : "choice-card"} role="radio" aria-checked={category === "steam"} onClick={() => setCategory("steam")}>
          <span className="choice-mark">{category === "steam" ? <Check size={12} /> : null}</span>
          <span className="choice-icon"><img src={steamMark} alt="" width={18} height={18} /></span>
          <strong>Steam 客户端</strong>
          <span className="choice-sub">{steamPath || "未检测到 Steam 目录"}</span>
          <span className="choice-meta">
            <span className="choice-row"><span>本地版本</span><b>{localVersion || "--"}</b></span>
            <span className="choice-row"><span>最新版本</span><b>{cloudVersion || "--"}</b></span>
            <InstallBadges badge={steamBadge} extension={steam.extension} />
          </span>
        </button>
        <button type="button" className={category === "browsers" ? "choice-card selected" : "choice-card"} role="radio" aria-checked={category === "browsers"} aria-description={browserSummary.detail} title={browserSummary.detail} onClick={() => setCategory("browsers")}>
          <span className="choice-mark">{category === "browsers" ? <Check size={12} /> : null}</span>
          <span className="choice-icon"><img src={chromeMark} alt="" width={18} height={18} /></span>
          <strong>浏览器扩展</strong>
          <span className="choice-sub">Chrome、Edge</span>
          <span className="choice-meta">
            <span className="choice-row"><span>{browserSummary.tone === "error" && browserSummary.registered !== null ? "已确认注册" : "已注册"}</span><b>{browserSummary.registered === null ? "--" : `${browserSummary.registered} 个浏览器`}</b></span>
            <span className="choice-row"><span>最新版本</span><b>{browserVersion}</b></span>
            <span><span className={`badge ${browserSummary.tone}`}>{browserSummary.label}</span></span>
          </span>
        </button>
      </div>
    </section>
  );
}

function SteamConfirm({ steam, action }) {
  const stage = steam.stage || "idle";
  const steamPath = steam.install_path || "";
  const localVersion = steam.version || "";
  const cloudVersion = steam.cloud_version || "";
  const badge = steamCardBadge(stage, steam.extension);
  const conflict = steam.registration?.conflict;
  const direct = action === "enable";
  return (
    <section>
      <h1>{direct ? "启用 Steam Buff" : "确认 Steam 安装"}</h1>
      <p className="page-copy">{direct
        ? "将打开 Steam 扩展管理页，确认 Steam Buff 开关。无需重新安装或重启。"
        : conflict ? "登记来源需要处理，Steam 将保持当前状态。"
        : action === "refresh-release" || action === "recheck" ? "请重新检查版本和本机状态。"
        : "校验扩展包后会退出并重新启动 Steam。请先退出正在运行的游戏。"}</p>
      <div className="confirm-card">
        <strong>Steam Buff</strong>
        <p className="confirm-path">{steamPath || "未检测到 Steam 目录"}</p>
        <div className="choice-meta">
          <span className="choice-row"><span>本地版本</span><b>{localVersion || "--"}</b></span>
          <span className="choice-row"><span>最新版本</span><b>{cloudVersion || "--"}</b></span>
          <InstallBadges badge={badge} extension={steam.extension} />
        </div>
      </div>
      {conflict ? <p className="page-note error" role="alert">{conflict}</p> : null}
      {!conflict && stage === "latest" ? <p className="page-note">修复登记会重启 Steam，无法强制覆盖同版本文件。请先退出游戏。</p> : null}
      {!direct && ["disabled", "pending_enable", "installed"].includes(steam.extension?.state_code) ? (
        <p className="page-note">仅需确认开关时，可按<HelpLink href={MANUAL_EXTENSIONS_GUIDE_URL}>教程打开扩展管理页</HelpLink>。</p>
      ) : null}
    </section>
  );
}

function InstallBadges({ badge, extension }) {
  return (
    <span className="install-badges">
      <span className={`badge ${badge.tone}`}>{badge.label}</span>
      {extension?.version_comparison < 0 ? <span className="badge accent">版本落后</span> : null}
      {extension?.version_comparison > 0 ? <span className="badge muted">本地版本较新</span> : null}
    </span>
  );
}

function BrowserConfirm({ latest, targets, toggleTarget, status, check, disabled }) {
  return (
    <section className="browser-step">
      <h1>选择要安装的浏览器</h1>
      <div className="card-grid browser-choice-grid" aria-busy={check === "checking" || undefined}>
        {["chrome", "edge"].map((target) => {
          const meta = targetMeta[target];
          const selected = targets.includes(target);
          const host = hostFor(status, target);
          const extension = host?.extension;
          const latestVersion = latestVersionOf(latest, target);
          const showLatest = latestVersion && (!extension?.version || extension.version_comparison < 0);
          const badge = browserExtensionBadge(extension, check);
          const profileError = badge.tone === "error" ? extension.message : "";
          const preflightError = host?.state_code === "check_failed" ? host.message : "";
          const errors = [...new Set([profileError, preflightError].filter(Boolean))];
          const registration = browserRegistrationView(host);
          const description = "browser-choice-" + target;
          return (
            <div className={selected ? "browser-choice is-selected" : "browser-choice"} key={target} role="group" aria-label={meta.label}>
              <button type="button" className="choice-card browser-choice-card" aria-label={meta.label} aria-describedby={description} aria-pressed={selected} disabled={disabled} onClick={() => toggleTarget(target)}>
                <span className="choice-mark check" aria-hidden="true">{selected ? <Check size={12} /> : null}</span>
                <span className="browser-name">
                  <span className="choice-icon"><img src={meta.mark} alt="" width={18} height={18} /></span>
                  <strong>{meta.label}</strong>
                </span>
                <span className="browser-card-state" id={description}>
                  {extension?.version ? <span className="browser-version">版本 {extension.version}</span> : null}
                  <InstallBadges badge={badge} extension={extension} />
                  {["pending_enable", "disabled"].includes(extension?.state_code) ? <span className="browser-available">可在 {target}://extensions 启用</span> : null}
                  {showLatest ? <span className="browser-available">可用版本 {latestVersion}</span> : null}
                  {extension?.state_code === "uninstalled" && extension.profile ? <span className="browser-available">配置「{extension.profile}」</span> : null}
                  {errors.length ? <span className="registration-error">{errors.join("。")}</span> : null}
                  {registration?.notice ? <span className="browser-registration-note">{registration.notice}</span> : null}
                </span>
              </button>
              <details className="browser-details">
                <summary><Info size={13} aria-hidden="true" />注册详情</summary>
                <dl>
                  <div><dt>当前用户注册版本</dt><dd>{host?.state_code === "update_url" ? "由更新地址提供" : host?.version || (host?.state_code === "unregistered" ? "未注册" : "待确认")}</dd></div>
                  {registration?.label ? <div><dt>登记来源</dt><dd>{registration.label}</dd></div> : null}
                  {extension?.profile ? <div><dt>最近使用的配置</dt><dd>{extension.profile}</dd></div> : null}
                </dl>
              </details>
            </div>
          );
        })}
      </div>
    </section>
  );
}

function HelpLink({ href, children }) {
  const [error, setError] = useState("");
  return (
    <>
      <a
        className="help-link"
        href={href}
        target="_blank"
        rel="noreferrer"
        onClick={async (event) => {
          event.preventDefault();
          setError("");
          try {
            await openExternalURL(href);
          } catch (error) {
            setError(messageFor(error));
          }
        }}
      >
        {children}
      </a>
      {error ? <span className="error" role="alert"> {error}</span> : null}
    </>
  );
}

function ManualExtensionsHint() {
  return (
    <p className="manual-hint">
      {MANUAL_EXTENSIONS_HINT}
      <HelpLink href={MANUAL_EXTENSIONS_GUIDE_URL}>{MANUAL_EXTENSIONS_GUIDE_URL}</HelpLink>
    </p>
  );
}

function EnableGuide() {
  return (
    <div className="enable-guide" aria-label="启用教程">
      <img
        className="enable-guide-media"
        src={enableGuide}
        alt="在扩展管理页打开 Steam Buff 开关"
        width={1191}
        height={515}
      />
      <p>
        请在弹出的 Steam 扩展管理页中开启 Steam Buff，如果未弹出【扩展管理页】可根据
        <HelpLink href={HELP_EXTENSIONS_PAGE_URL}>手动开启扩展管理页</HelpLink>
        教程手动开启。
      </p>
      <p>
        安装器使用存在问题？
        <HelpLink href={HELP_FAQ_URL}>点我查看常见问题处理</HelpLink>
      </p>
    </div>
  );
}

function SteamRun({ steam, isOperating, canRestart }) {
  const stage = steam.stage || "idle";
  const progress = Math.round(Number(steam.progress ?? 0) * 100);
  const note = stage === "waiting_for_enable"
    ? "Steam Buff 已载入，等待启用"
    : (stage === "failed" ? (steam.direct ? "启用状态未确认" : "安装失败") : steam.message || steamStageLabel(stage, steam.version));
  const steps = steam.direct ? steamFlowSteps.filter(item => ["check", "open", "enable"].includes(item.id)) : steamFlowSteps;
  const showCEF = steam.cef_state && ["waiting_cef", "waiting_main_window", "opening_extensions", "main_window_timeout", "failed"].includes(stage);
  return (
    <section>
      <h1>{steam.direct ? "确认 Steam Buff 开关" : "安装到 Steam"}</h1>
      <p className="page-copy" role="status">{note}</p>
      <div className="run-card" aria-busy={isSteamActive(stage) || isOperating || undefined}>
        <div className="run-head">
          <label htmlFor="steam-install-progress">{steam.direct ? "确认进度" : "安装进度"}</label>
          <b>{progress}%</b>
        </div>
        <progress id="steam-install-progress" className="progress-track" max={100} value={progress}>{progress}%</progress>
        <div className={steam.direct ? "steam-steps direct" : "steam-steps"}>
          {steps.map((item, index) => {
            const status = steamStepStatus(stage, item.id, steam.failed_stage);
            return (
              <div className={`steam-step ${status}`} key={item.id}>
                <span>{status === "completed" ? <Check size={12} /> : index + 1}</span>
                <strong>{item.label}</strong>
              </div>
            );
          })}
        </div>
        {stage === "waiting_for_enable" ? <EnableGuide /> : null}
        {showCEF ? <p className="page-note">{steamCEFLabel(steam.cef_state)}</p> : null}
        {stage === "main_window_timeout" ? <p className="page-note">若 Steam 正在登录或更新，可以继续等待。重启 Steam 会中断当前登录。</p> : null}
        {canRestart ? <p className="page-note">以调试模式重启会先退出 Steam，请先退出正在运行的游戏。</p> : null}
      </div>
    </section>
  );
}

function SteamDiagnostic({ steam, appVersion, error }) {
  const [feedback, setFeedback] = useState("");
  const copy = async () => {
    const info = [
      `安装器 ${appVersion}`,
      `阶段 ${steam.failed_stage || "未能读取"}`,
      `预期扩展版本 ${(steam.direct ? steam.version : steam.cloud_version) || "未能读取"}`,
      `实际载入版本 ${steam.observed_version || "未能读取"}`,
      `Steam 主进程 ${steam.running_known ? (steam.running ? "运行中" : "未运行") : "未检测"}`,
      `CEF ${steamCEFLabel(steam.cef_state)}`,
      error,
    ].join("\n");
    try {
      await api.CopySteamDiagnostic(info);
      setFeedback("已复制");
    } catch (copyError) {
      setFeedback(`复制失败：${messageFor(copyError)}`);
    }
  };
  return (
    <div className="steam-diagnostic">
      <button className="secondary-button" type="button" onClick={copy}>复制诊断信息</button>
      <span role="status">{feedback}</span>
    </div>
  );
}

function BrowserRun({ operation, results }) {
  const progress = Math.round(Number(operation.progress ?? 0) * 100);
  return (
    <section>
      <h1>{operation.running ? "正在注册浏览器扩展" : "注册未全部完成"}</h1>
      <p className="page-copy">{operation.stage || "安装进度"}</p>
      <div className="run-card">
        <div className="run-head">
          <label htmlFor="browser-install-progress">安装进度</label>
          <b>{progress}%</b>
        </div>
        <progress id="browser-install-progress" className="progress-track" max={100} value={progress}>{progress}%</progress>
        <BrowserResults results={results} />
      </div>
    </section>
  );
}

function BrowserResults({ results, browsers, check, profiles }) {
  if (!results.length) return null;
  return (
    <ul className="browser-result-list" aria-label="浏览器状态" aria-busy={check === "checking" || undefined} aria-live="polite">
      {results.map(result => {
        const meta = targetMeta[result.target];
        const host = hostFor(browsers, result.target);
        const summary = browserResultSummary(result, host?.extension, check);
        const registration = browserRegistrationView(host);
        return (
          <li className="browser-result-row" key={result.target}>
            <span className="choice-icon" aria-hidden="true">{meta ? <img src={meta.mark} alt="" width={18} height={18} /> : null}</span>
            <div className="browser-result-info">
              <strong>{meta?.label || result.target}</strong>
              {profiles?.[result.target] ? <span className="browser-result-profile">配置「{profiles[result.target]}」</span> : null}
              {summary.detail ? <p>{summary.detail}</p> : null}
              {registration?.notice ? <p>{registration.notice}</p> : null}
            </div>
            <div className="browser-result-state">
              {summary.version ? <span className="browser-version">{summary.version}</span> : null}
              <InstallBadges badge={summary} extension={result.success ? host?.extension : null} />
            </div>
          </li>
        );
      })}
    </ul>
  );
}

function FinishHero({ steam }) {
  const logoRef = useRef(null);
  const summary = finishSummaryRows(steam);
  useEffect(() => {
    const node = logoRef.current;
    const timer = window.setTimeout(() => {
      node?.classList.add("is-celebrating");
      if (window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches) return;
      startCelebration(node?.closest(".content-finish") || document.body);
    }, 180);
    return () => {
      window.clearTimeout(timer);
      node?.classList.remove("is-celebrating");
      stopCelebration();
    };
  }, []);
  return (
    <section className="complete-step">
      <div className="complete-copy">
        <span className="complete-logo" ref={logoRef} aria-hidden="true">
          <img src={logo} alt="" width={84} height={84} />
        </span>
        <header>
          <h1>Steam Buff 已启用</h1>
        </header>
      </div>
      {summary.length ? (
        <dl className="complete-summary">
          {summary.map((row) => (
            <div key={row.label}>
              <dt>{row.label}</dt>
              <dd>{row.value}</dd>
            </div>
          ))}
        </dl>
      ) : null}
    </section>
  );
}

function FinishStep({ steam, category, results, browsers, check, profiles }) {
  if (category === "steam") return <FinishHero steam={steam} />;
  const awaitingLoad = check === "ready" && results.length > 0 && results.every(result => {
    const extension = hostFor(browsers, result.target)?.extension;
    return result.success && ["registered", "not_loaded", "not_installed", "unknown"].includes(extension?.state_code);
  });
  return (
    <section className="browser-step">
      <h1>浏览器安装状态</h1>
      {awaitingLoad ? <p className="browser-finish-status" role="status">已写入注册记录，等待浏览器加载。</p> : null}
      <BrowserResults results={results} browsers={browsers} check={check} profiles={profiles} />
    </section>
  );
}

function CloseBrowserDialog({ targets, profiles, force, onCancel, onConfirm }) {
  const dialogRef = useRef(null);
  const copy = browserClosePrompt(targets, profiles, force);
  useEffect(() => {
    const node = dialogRef.current;
    if (!node) return undefined;
    if (!node.open) node.showModal();
    return () => {
      if (node.open) node.close();
    };
  }, []);
  return (
    <dialog
      ref={dialogRef}
      className="app-dialog"
      closedby="closerequest"
      aria-modal="true"
      aria-labelledby="close-browser-title"
      onCancel={(event) => {
        event.preventDefault();
        onCancel();
      }}
    >
      <h2 id="close-browser-title">{copy.title}</h2>
      <p>{copy.body}</p>
      <div className="dialog-actions">
        <button className="secondary-button" type="button" onClick={onCancel}>{copy.cancelLabel}</button>
        <button className={force ? "primary-button danger" : "primary-button"} type="button" onClick={onConfirm}>{copy.confirmLabel}</button>
      </div>
    </dialog>
  );
}

function messageFor(error) {
  const raw = error?.message || String(error) || "操作失败";
  if (typeof raw !== "string") return String(raw);
  try {
    const parsed = JSON.parse(raw);
    if (parsed && typeof parsed.message === "string" && parsed.message.trim()) return parsed.message;
  } catch {
    // Keep plain runtime messages unchanged.
  }
  return raw;
}

createRoot(document.getElementById("root")).render(<App />);
