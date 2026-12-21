import type { LauncherSettings, MenuBarPreview, Preferences, StartupSettings } from "./mygo";
import { t, type Language } from "./i18n";

export function batteryMenuHint(managed: boolean, hidden: boolean): string {
  if (!managed) return t(hidden ? "选择图标样式或开启百分比以显示电池。" : "点击菜单栏电池图标，查看电量和功耗。");
  return t(hidden ? "电池已隐藏，可从 RockshinOps 菜单打开「充电管理」。" : "点击菜单栏电池图标，调节上限或临时充满。");
}

export const alertKinds = ["cpu", "disk", "power", "batteryHeat", "charged"] as const;

export const menuBarChoices = [
  ["disk", "磁盘剩余", "当前用户可写的剩余容量"],
  ["cpu", "CPU", "全部逻辑核心的总使用率"],
  ["memory", "内存", "已用内存占总内存的比例"],
  ["gpu", "GPU", "图形处理器使用率，不可用时显示 —"],
  ["network", "网络速度", "物理网络接口的下载与上传速度"],
  ["battery", "电池", "剩余电量，无电池时显示 —"],
] as const;

export interface SettingsState {
  startup: StartupSettings | null;
  startupBusy: boolean;
  startupError: string;
  launcher: LauncherSettings | null;
  launcherBusy: boolean;
  launcherError: string;
  preferences: Preferences | null;
  chargeManagementDraft: boolean;
  chargeBusy?: boolean;
  alertDraft: Preferences["alerts"];
  alertError: string;
  menuBarDraft: string[];
  energyThresholdDraft: number;
  batteryIconDraft: Preferences["batteryIcon"];
  trayPreview: MenuBarPreview | null;
  languageDraft: Language;
  updateProxyDraft: boolean;
  displayKeysDraft: boolean;
  sidebarToolsDraft: Preferences["sidebarTools"];
  preferencesBusy: boolean;
  preferencesError: string;
}

export function chargeManagementSwitch(state: SettingsState) {
  const managed = !!state.preferences?.chargeManagement;
  const switching = !!state.preferencesBusy && state.chargeManagementDraft !== managed;
  const disabled = !state.preferences || !!state.chargeBusy || state.preferencesBusy;
  const hint = switching ? t("正在保存…") : managed ? t("关闭后恢复原充电上限。") : t("仅监测电池状态。开启后可设置充电上限或临时充满。");
  return { managed, switching, disabled, hint };
}

export function preferencesDirty(state: SettingsState): boolean {
  const saved = state.preferences;
  return !!saved && (
    state.chargeManagementDraft !== saved.chargeManagement ||
    alertKinds.some(kind => state.alertDraft[kind] !== saved.alerts[kind]) ||
    state.energyThresholdDraft !== saved.energyThreshold ||
    state.batteryIconDraft.style !== saved.batteryIcon.style ||
    state.batteryIconDraft.showPercent !== saved.batteryIcon.showPercent ||
    state.batteryIconDraft.lowPowerColor !== saved.batteryIcon.lowPowerColor ||
    state.displayKeysDraft !== saved.displayKeys ||
    state.updateProxyDraft !== saved.updateUseSystemProxy ||
    state.languageDraft !== saved.language ||
    JSON.stringify(state.menuBarDraft) !== JSON.stringify(saved.menuBarItems) ||
    state.sidebarToolsDraft.calculator !== saved.sidebarTools.calculator ||
    state.sidebarToolsDraft.clipboard !== saved.sidebarTools.clipboard
  );
}

// A later edit can arrive while the native write is waiting for disk access.
export function restoreFailedPreferences(state: SettingsState, saved: Preferences, pending: Preferences) {
  if (state.chargeManagementDraft === pending.chargeManagement) state.chargeManagementDraft = saved.chargeManagement;
  if (state.energyThresholdDraft === pending.energyThreshold) state.energyThresholdDraft = saved.energyThreshold;
  if (state.languageDraft === pending.language) state.languageDraft = saved.language as Language;
  if (state.displayKeysDraft === pending.displayKeys) state.displayKeysDraft = saved.displayKeys;
  if (state.updateProxyDraft === pending.updateUseSystemProxy) state.updateProxyDraft = saved.updateUseSystemProxy;
  for (const key of alertKinds) {
    if (state.alertDraft[key] === pending.alerts[key]) state.alertDraft[key] = saved.alerts[key];
  }
  for (const key of ["calculator", "clipboard"] as const) {
    if (state.sidebarToolsDraft[key] === pending.sidebarTools[key]) state.sidebarToolsDraft[key] = saved.sidebarTools[key];
  }
  for (const key of ["style", "showPercent", "lowPowerColor"] as const) {
    if (state.batteryIconDraft[key] === pending.batteryIcon[key]) {
      state.batteryIconDraft = { ...state.batteryIconDraft, [key]: saved.batteryIcon[key] };
    }
  }
  const changed = menuBarChoices.map(([key]) => key).filter(key => state.menuBarDraft.includes(key) !== pending.menuBarItems.includes(key));
  state.menuBarDraft = changed.length ? menuBarChoices.map(([key]) => key).filter(key =>
    (changed.includes(key) ? state.menuBarDraft : saved.menuBarItems).includes(key)) : [...saved.menuBarItems];
}
