import { appEnergy } from "../rockshinops.json";
import { escapeHTML as e } from "./format";
import { t } from "./i18n";
import { appIcon, icon } from "./icons";
import type { Battery, Care as BatteryCare, ChargePanelSnapshot } from "./mygo";
import { chargeManagementSwitch, initialPreferencesState } from "./preferences-store";
import type { ViewState } from "./views";

export interface BatteryCareState {
  care?: BatteryCare;
  careReadError?: string;
  chargeBusy?: boolean;
  chargeError?: string;
  chargeDraft?: string;
  writingLimit?: number;
  applyWhenIdle?: boolean;
  afterHelperApproval?: () => void;
  paused?: boolean;
}

export interface ChargePanelState extends BatteryCareState {
  snapshot: { battery: Battery; lowPower?: ChargePanelSnapshot["lowPower"] };
  powerError?: string;
  powerSetup?: string;
}

function locked(state: BatteryCareState) {
  const c = state.care;
  return state.paused || state.chargeBusy || c?.helperRecovery || c?.conflict || (c?.temporary && !c.topUpFrom);
}

export function chargeTarget(c: BatteryCare, draft: string): number | null {
  if (!/^\d{1,3}$/.test(draft)) return null;
  const n = Number(draft);
  return c.levels.includes(n) || (c.customMin && n >= c.customMin && n < 100) ? n : null;
}

function isSMC(c?: BatteryCare) {
  return c?.backend === "smc-firmware" || c?.backend === "smc-inhibit";
}

export function needsChargeHelper(c: BatteryCare, target: number) {
  return !!c.helper && c.helper !== "manual" && c.helper !== "enabled" && (isSMC(c) || !c.levels.includes(target));
}

function helperAction(helper: string) {
  if (helper === "offline") return t("修复助手");
  return helper === "approval" ? t("前往批准") : t("启用助手");
}

function helperStatus(c: BatteryCare) {
  if (c.helper === "offline") return t("限充助手无法连接");
  if (c.helper === "enabled") return t("限充助手已启用，按需运行");
  return c.helper === "approval" ? t("限充助手待批准") : t("限充助手未启用");
}

function setupInEditor(state: BatteryCareState): boolean {
  const c = state.care;
  if (!c || c.helperRecovery || c.conflict || state.paused) return false;
  if (c.backend === "powerui" && c.helper === "offline") return false;
  if (c.temporary) return !!c.topUpFrom && needsChargeHelper(c, c.topUpFrom);
  if (isSMC(c) && c.helper && c.helper !== "manual" && c.helper !== "enabled") return true;
  if (state.chargeDraft == null) return false;
  const target = chargeTarget(c, state.chargeDraft);
  return target != null && target !== c.limit && needsChargeHelper(c, target);
}

function authorizeOnce(state: BatteryCareState, c: BatteryCare, target: number | null, primary = false): string {
  if (c.helperRecovery || c.backend !== "powerui" || c.helper !== "offline" || !target || target === c.limit || c.levels.includes(target)) return "";
  return `<button ${primary ? 'class="primary-button"' : ""} data-charge="authorize" data-limit="${target}" ${locked(state) ? "disabled" : ""}>${t("单次授权至 {{limit}}%", { limit: target })}</button>`;
}

function batteryStatus(b: Battery) {
  return b.charging ? t("正在充电") : b.externalPower ? t("已连接电源") : t("使用电池");
}

function chargeStateHint(b: Battery, c: BatteryCare) {
  if (b.error || c.temporary || c.conflict || c.error) return "";
  if (b.externalPower && c.limitRegistered && b.percent >= c.limit) {
    if (b.charging) return t("上限已设定，电池仍在充电。");
    if (!c.pending) return t("限充已生效，电池已停止充电。");
  }
  if (c.pending) return b.externalPower ? t("已保存，尚未确认系统执行此上限。") : t("已保存，接电后确认限充状态。");
  if (!b.externalPower) return "";
  if (b.charging) return b.percent >= c.limit && c.limit < 100 ? t("上限已设定，电池仍在充电。") : "";
  if (b.percent >= c.limit || c.backend !== "powerui") return "";
  const held = c.optimizedLimit;
  if (held && b.percent >= held) {
    return c.limit === 100 ? t("macOS 优化充电在 {{held}}% 暂停。", { held })
      : t("macOS 优化充电在 {{held}}% 暂停，手动上限仍为 {{limit}}%。", { held, limit: c.limit });
  }
  return c.limit < 100 && b.percent < c.limit - 5 ? t("上限已设为 {{limit}}%，等待系统恢复充电。", { limit: c.limit }) : "";
}

function powerSwitch(state: ChargePanelState): string {
  const { battery, lowPower } = state.snapshot;
  if (battery.externalPower || lowPower == null) return "";
  return `<button type="button" class="battery-mode" role="switch" aria-checked="${lowPower}" data-action="toggle-battery-low-power" data-row-key="battery-mode"
    title="${t("仅调整电池供电时的能耗模式。")}" ${state.chargeBusy ? "disabled" : ""}>
    ${icon("leaf")}${t("低电量模式")}<span aria-hidden="true"></span>
  </button>`;
}

function powerFeedback(state: ChargePanelState): string {
  const { powerError, powerSetup } = state;
  if (powerSetup) {
    const hint = powerSetup === "approval" ? t("请在系统设置中允许 RockshinOps 在后台运行。")
      : powerSetup === "offline" ? t("限充助手无法连接") : t("切换低电量模式需要先批准限充助手。");
    return `<div class="charge-actions">
      <p class="charge-hint" role="status">${hint}</p>
      <button data-action="enable-power-helper" ${state.chargeBusy ? "disabled" : ""}>${helperAction(powerSetup)}</button>
    </div>`;
  }
  return powerError ? `<div class="charge-actions">
    <p class="charge-error" role="alert">${e(powerError)}</p>
    <button data-action="open-power-settings">${t("macOS 电池设置")}</button>
  </div>` : "";
}

function chargeEditor(state: ChargePanelState, c: BatteryCare, popup: boolean): string {
  const b = state.snapshot.battery;
  const disabled = state.paused || c.helperRecovery || c.conflict || c.temporary || (state.chargeBusy && state.writingLimit == null);
  const saved = c.topUpFrom || c.limit;
  const draft = c.helperRecovery || c.temporary || c.conflict ? String(saved) : state.chargeDraft ?? String(state.writingLimit ?? saved);
  const target = chargeTarget(c, draft);
  const mark = target ?? state.writingLimit ?? saved;
  const minimum = c.customMin || c.levels[0]!;
  const topUp = c.topUpFrom;
  const canTopUp = b.externalPower && b.percent < 100 && (state.writingLimit ?? c.limit) < 100;
  const status = batteryStatus(b);
  const level = Math.min(100, Math.max(0, b.percent));
  const center = Math.max(26, level / 2);
  const statusAt = Math.abs(mark - center) < 13 ? 75 : center;
  const fullAction = topUp ? t("恢复限充") : t("临时充满");
  const mode = popup ? powerSwitch(state) : "";
  const setup = setupInEditor(state) && (!mode || !!topUp || state.chargeDraft != null);
  const authorize = authorizeOnce(state, c, topUp || (state.chargeDraft != null ? target : null), !mode);
  const setupButton = setup ? `<button ${mode ? "" : 'class="primary-button"'} data-action="enable-charge-helper" ${state.chargeBusy ? "disabled" : ""}>${helperAction(c.helper)}</button>` : "";
  const resume = mode && topUp ? `<button data-charge="cancel" ${locked(state) ? "disabled" : ""}>${fullAction}</button>` : "";
  const action = setup && state.powerSetup ? "" : setupButton || authorize || resume;
  const primary = mode || action || `<button class="charge-full" title="${fullAction}" aria-label="${fullAction}" data-charge="${topUp ? "cancel" : "topUp"}" ${state.writingLimit != null && canTopUp ? "data-writing " : ""}${locked(state) || (!topUp && !canTopUp) ? "disabled" : ""}>${popup && !topUp ? t("充满") : fullAction}${icon(topUp ? "refresh" : "plus-circle")}</button>`;
  const invalid = target == null && draft.length >= 2;
  const hint = state.paused ? t("恢复实时视图后可调整上限。")
    : authorize && !topUp ? t("当前上限仍为 {{limit}}%，单次授权仅应用本次更改。", { limit: c.limit })
    : setup ? c.helper === "offline" ? t("修复将重新注册限充助手，可能需要再次批准。")
      : c.helper === "approval" ? t("请在系统设置中允许 RockshinOps 在后台运行。")
      : topUp ? t("等待恢复 {{limit}}% 上限", { limit: topUp })
      : isSMC(c) ? t("此 Mac 通过硬件限充，首次使用需批准助手，之后按需启动。")
      : t("启用助手后才会应用新上限，当前上限仍为 {{limit}}%。", { limit: c.limit })
    : invalid ? c.customMin
      ? t("请输入 {{min}} 到 100 之间的整数。", { min: minimum }) : t("请选择系统支持的档位。")
    : c.helperRecovery || state.chargeBusy || state.chargeError || state.careReadError || mark !== saved ? "" : chargeStateHint(b, c);
  return `<div class="charge-toolbar">
    <label class="charge-edit">${popup ? t("限制：") : t("上限")}<span><input data-charge-input="text" aria-label="${t("充电上限")}" type="text" inputmode="numeric" autocomplete="off" maxlength="3" value="${e(draft)}" aria-invalid="${invalid}" ${disabled ? "disabled" : ""}>%</span></label>
    ${primary}
    ${popup ? `<button class="charge-settings" data-action="charge-options" aria-label="${t("电源管理")}" title="${t("电源管理")}">${icon("grid")}</button>` : ""}
  </div>
  <div class="charge-meter" data-charging="${b.charging}" data-low-power="${popup && !b.externalPower && !!state.snapshot.lowPower}" style="--level:${level}%;--target:${mark}%;--start:${minimum}%">
    <span class="charge-fill"></span><strong>${Math.round(b.percent)}%</strong>
    <span class="charge-status" style="left:${statusAt}%" title="${status}">
      ${b.externalPower ? icon("plug") + icon(b.charging ? "plus" : "pause") : icon("battery")}
      <span class="sr-only">${status}</span>
    </span>
    <i class="charge-tick" aria-hidden="true"></i>
    <i class="charge-thumb"></i>
    <input data-charge-input="slider" type="range" aria-label="${t("调节充电上限")}" aria-valuetext="${mark}%" min="${c.customMin || 0}" max="${c.customMin ? 100 : c.levels.length - 1}" step="1" value="${c.customMin ? mark : c.levels.indexOf(mark)}" ${disabled ? "disabled" : ""}>
  </div>
  ${mode && action ? `<div class="charge-actions"><span class="charge-hint">${e(hint || t("等待恢复 {{limit}}% 上限", { limit: topUp }))}</span>${action}</div>`
    : hint ? `<p class="charge-hint" role="status">${e(hint)}</p>` : ""}`;
}

function chargePresets(state: BatteryCareState, c: BatteryCare): string {
  const levels = c.levels.map(level => {
    const active = level === (c.helperRecovery ? c.limit : state.writingLimit ?? c.limit) && !c.temporary;
    return `<button type="button" data-charge="limit" data-limit="${level}" class="${active ? "selected" : ""}" aria-pressed="${active}" ${locked(state) || c.temporary ? "disabled" : ""}>${level}%</button>`;
  }).join("");
  return `<div class="charge-levels" role="group" aria-label="${t("充电上限")}">${levels}</div>`;
}

function batteryOverview(state: ChargePanelState, popup: boolean): string {
  const b = state.snapshot.battery;
  const mode = popup ? powerSwitch(state) : "";
  return `<section class="charge-controls${state.paused ? " flow-paused" : ""}" aria-label="${t("电池")}">
    ${b.error ? `<p class="charge-error" role="alert">${e(b.error)}</p>` :
      `<div class="charge-toolbar"><strong>${t("电池")} ${Math.round(b.percent)}%</strong>${mode || `<span class="charge-hint">${batteryStatus(b)}</span>`}</div>
      ${powerFeedback(state)}
      ${powerFlow(b)}`}
    ${popup ? energyActivity(state) : ""}
  </section>`;
}

export function chargeControls(state: ChargePanelState, popup = true): string {
  const c = state.care;
  if (!c?.managementEnabled) return batteryOverview(state, popup);
  const error = state.chargeError || state.careReadError || c?.error;
  const fallback = popup ? `<div class="charge-toolbar"><strong>${t("充电上限")}</strong>${powerSwitch(state)}<button data-action="charge-options">${t("电源管理")}</button></div>` : "";
  return `<section class="charge-controls${state.paused ? " flow-paused" : ""}" aria-label="${t("充电上限")}" aria-busy="${!!state.chargeBusy}">
    ${c?.levels?.length ? chargeEditor(state, c, popup) : fallback + (error ? "" : t("读取中…"))}
    ${powerFeedback(state)}
    ${popup && (c.helper === "offline" || (c.helperRecovery && ["off", "approval", "missing"].includes(c.helper))) && !state.powerSetup && !setupInEditor(state) ? `<div class="charge-actions">
      <span class="charge-hint">${helperStatus(c)}</span>
      <button data-action="enable-charge-helper" ${state.chargeBusy ? "disabled" : ""}>${helperAction(c.helper)}</button>
    </div>` : ""}
    ${error || c?.conflict ? `<p class="charge-error" role="alert">${e(error || t("请先退出 AlDente，避免同时控制充电。"))}</p>` : ""}
    ${!popup && c?.levels?.length ? chargePresets(state, c) : ""}
    ${powerFlow(state.snapshot.battery)}
    ${popup ? energyActivity(state) : ""}
    ${popup && c?.levels?.length && !c.temporary && !c.conflict ? `<p class="charge-edit-hint">${t("长按编辑充电上限。")}</p>` : ""}
  </section>`;
}

function helperControls(state: BatteryCareState): string {
  const c = state.care;
  if (!c?.helper || c.helper === "manual") return "";
  const registered = ["enabled", "approval", "offline"].includes(c.helper);
  const neededForResume = c.topUpFrom && (isSMC(c) || !c.levels.includes(c.topUpFrom));
  const canSetUp = c.managementEnabled && (c.customMin || c.helperRecovery) && c.helper !== "enabled" && !setupInEditor(state);
  if (!registered && !canSetUp) return "";
  return `<div class="charge-actions">
    <p class="charge-hint">${helperStatus(c)}</p>
    ${canSetUp ? `<button data-action="enable-charge-helper" ${state.chargeBusy ? "disabled" : ""}>${helperAction(c.helper)}</button>` : ""}
    ${registered && !c.helperRecovery && !neededForResume ? `<button data-action="remove-charge-helper" ${state.chargeBusy ? "disabled" : ""}>${t("移除助手")}</button>` : ""}
  </div>`;
}

function chargeOptions(state: BatteryCareState): string {
  const c = state.care;
  const hint = c?.topUpFrom ? t("充满或拔电后恢复至 {{limit}}%。", { limit: c.topUpFrom })
    : c?.temporary ? t("系统已临时暂停限充。")
    : c?.original && c.helper !== "enabled" && (isSMC(c) || (c.customMin && !c.levels.includes(c.original))) ? t("恢复原上限 {{limit}}% 需要手动授权。", { limit: c.original })
    : c?.original ? t("退出时恢复至 {{limit}}%，下次启动时重新应用当前上限。", { limit: c.original })
    : "";
  return `<div class="charge-policy" aria-busy="${!!state.chargeBusy}">
    ${hint ? `<div class="charge-actions"><p class="charge-hint">${e(hint)}</p>${c?.original ? authorizeOnce(state, c, c.original) || `<button data-charge="restore" ${locked(state) ? "disabled" : ""}>${t("恢复原值")}</button>` : ""}</div>` : ""}
    ${helperControls(state)}
    <button class="charge-system" data-action="open-battery-settings">${t("macOS 电池设置")}</button>
  </div>`;
}

export function chargeManagement(state: ViewState): string {
  const prefs = state.prefs ?? initialPreferencesState();
  const { managed, switching, disabled, hint } = chargeManagementSwitch(prefs, state.chargeBusy || state.care?.helperRecovery);
  const panel = { ...state, snapshot: state.snapshot!, chargeBusy: state.chargeBusy || switching };
  return `<div id="charge-management" tabindex="-1">
    <div class="charge-master" aria-busy="${switching}">
      <div><span id="charge-master-label">${t("充电管理")}</span>
        <p id="charge-master-hint" class="charge-hint">${hint}</p>
        ${prefs.preferencesError ? `<p class="charge-error" role="alert">${e(prefs.preferencesError)}</p>` : ""}
      </div>
      <button type="button" class="switch" role="switch" data-action="toggle-charge-management" aria-checked="${managed}" aria-labelledby="charge-master-label" aria-describedby="charge-master-hint" ${disabled ? "disabled" : ""}><span></span></button>
    </div>
    ${managed ? chargeControls(panel, false) : batteryOverview(panel, false)}
    <div class="charge-options">
      ${energyActivity(panel)}
      <div class="charge-row"><span id="energy-threshold">${t("高功耗阈值")}</span>
        <div class="charge-levels energy-threshold" role="group" aria-labelledby="energy-threshold">
          ${[t("低"), t("中"), t("高")].map((label, level) => {
            const selected = prefs.draft.energyThreshold === level;
            return `<button type="button" data-energy-threshold="${level}" data-focus-key="energy-${level}" class="${selected ? "selected" : ""}" aria-pressed="${selected}" ${prefs.preferences ? "" : "disabled"}>${label}</button>`;
          }).join("")}
        </div>
      </div>
      <p class="charge-hint">${t("按最近 {{seconds}} 秒的能耗影响判断。阈值越高，显示的应用越少。", { seconds: appEnergy.windowSeconds })}</p>
      ${managed && state.care?.managementEnabled ? chargeOptions(panel) : ""}
      ${!managed && state.care && !state.care.managementEnabled ? helperControls(panel) : ""}
      ${!managed && !state.care?.managementEnabled && state.chargeError ? `<p class="charge-error" role="alert">${e(state.chargeError)}</p>` : ""}
    </div>
  </div>`;
}

// Collapse only readings that would display as 0.00 W. Missing data stays unknown.
function flowWatts(watts: number | null) {
  return watts != null && Math.abs(watts).toFixed(2) === "0.00" ? 0 : watts;
}

function powerReading(watts: number | null, compact = false) {
  if (watts == null) return "—";
  const value = Math.abs(watts);
  return `${value.toFixed(compact && value >= 1 ? 0 : 2)} W`;
}

function flowDevice(name: "plug" | "laptop" | "battery" | "battery-charging", label: string, watts?: number | null) {
  const symbol = name === "battery-charging" ? icon("flow-battery") + icon("energy")
    : name === "battery" ? icon("flow-battery") : icon(name);
  return `<div class="flow-device" data-device="${name}" ${watts ? "data-live" : ""} title="${label}">
    <span class="sr-only">${label}</span><span class="flow-icon">${symbol}</span>
    ${watts === undefined || watts === 0 ? "" : `<strong>${powerReading(watts, true)}</strong>`}
  </div>`;
}

function flowLink(label: string, watts: number | null, branch: "upper" | "lower") {
  return `<div class="flow-link${watts ? " active" : ""}" data-branch="${branch}" title="${label}">
    <i></i><span class="sr-only">${label}</span><strong>${powerReading(watts)}</strong>
  </div>`;
}

export function powerFlow(b: Battery): string {
  const watts = flowWatts(b.watts);
  const inputWatts = flowWatts(b.inputWatts);
  const systemWatts = flowWatts(b.systemWatts);
  const battery = !watts ? t("电池充放电功率") : watts > 0 ? t("电池充入") : t("电池输出");
  const system = t("系统负载");
  const input = t("电源输入");
  const group = `role="group" aria-label="${t("电力流向")}"`;
  const single = (from: string, label: string, power: number | null, to: string) =>
    power === 0 ? "" : `<div class="power-flow flow-single" ${group}>${from}${flowLink(label, power, "upper")}${to}</div>`;
  const merge = watts != null && watts < 0;
  if (!b.externalPower || (merge && inputWatts === 0)) {
    return single(flowDevice("battery", t("电池")), battery, watts, flowDevice("laptop", system, systemWatts));
  }
  const adapter = flowDevice("plug", input, inputWatts);
  if (watts === 0) {
    return single(adapter, system, systemWatts, flowDevice("laptop", system));
  }
  const cell = flowDevice(watts != null && watts > 0 ? "battery-charging" : "battery", battery);
  if (!merge && systemWatts === 0) {
    return single(adapter, battery, watts, cell);
  }

  // When the battery supplements AC, both sources feed the system.
  const other = merge ? inputWatts : systemWatts;
  // Reserve room for the endpoint icons and divide the remaining height by measured power.
  const share = watts == null || other == null ? 0.5 : Math.abs(watts) / (Math.abs(watts) + other);
  const upper = Math.round(20 + 80 * share);
  return `<div class="power-flow ${merge ? "flow-merge" : "flow-split"}" style="--upper:${upper}px" ${group}>
    ${merge ? flowDevice("laptop", system, systemWatts) : adapter}
    ${flowLink(battery, watts, "upper")}
    ${cell}
    ${flowLink(merge ? input : system, other, "lower")}
    ${merge ? flowDevice("plug", input) : flowDevice("laptop", system)}
  </div>`;
}

function energyActivity(state: ChargePanelState): string {
  const energy = state.care?.energy;
  const error = energy?.error || state.careReadError;
  if (error) return `<div class="charge-activity" title="${e(error)}">${t("无法读取应用能耗")}</div>`;
  if (!energy) return `<div class="charge-activity" aria-busy="true">${t("正在读取应用能耗…")}</div>`;
  const source = `${energy.source} · ${t("最近 {{seconds}} 秒的能耗影响", { seconds: appEnergy.windowSeconds })}`;
  if (!energy.apps.length) return `<div class="charge-activity" title="${e(source)}">${t("没有高功耗的应用程序")}</div>`;
  return `<div class="charge-activity">
    <strong>${t("高功耗：")}</strong>
    <ul>${energy.apps.map(app => `<li title="${e(app.name)} · ${e(source)} · ${Math.round(app.impact)}">
      <span>${e(app.name)}</span>${appIcon(app.path, true)}
    </li>`).join("")}</ul>
  </div>`;
}
