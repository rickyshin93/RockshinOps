import { appEnergy, defaultAlerts, defaultBatteryIcon } from "../rockshinops.json";
import { t, type Language } from "./i18n";
import { Launcher, Preferences as PreferencesIPC, System, type LauncherAppearance, type LauncherSettings, type MenuBarPreview, type Preferences, type StartupSettings } from "./mygo";
import { singleFlight } from "./single-flight";

export const alertKinds = ["cpu", "disk", "power", "batteryHeat", "charged"] as const;
export type AlertKind = (typeof alertKinds)[number];

export const menuBarChoices = [
  ["disk", "磁盘剩余", "当前用户可写的剩余容量"],
  ["cpu", "CPU", "全部逻辑核心的总使用率"],
  ["memory", "内存", "已用内存占总内存的比例"],
  ["gpu", "GPU", "图形处理器使用率，不可用时显示 —"],
  ["network", "网络速度", "物理网络接口的下载与上传速度"],
  ["battery", "电池", "剩余电量，无电池时显示 —"],
] as const;

export function batteryMenuHint(managed: boolean, hidden: boolean): string {
  if (!managed) return t(hidden ? "选择图标样式或开启百分比以显示电池。" : "点击菜单栏电池图标，查看电量和功耗。");
  return t(hidden ? "电池已隐藏，可从 RockshinOps 菜单打开「充电管理」。" : "点击菜单栏电池图标，调节上限或临时充满。");
}

export function defaultPreferencesDraft(): Preferences {
  return {
    chargeManagement: false,
    alerts: { ...defaultAlerts },
    displayKeys: false,
    menuBarItems: [],
    energyThreshold: appEnergy.defaultLevel,
    batteryIcon: { ...defaultBatteryIcon },
    language: "system",
    updateUseSystemProxy: false,
    sidebarTools: { calculator: false, clipboard: false },
  };
}

function clonePreferences(p: Preferences): Preferences {
  return {
    ...p,
    alerts: { ...p.alerts },
    batteryIcon: { ...p.batteryIcon },
    menuBarItems: [...p.menuBarItems],
    sidebarTools: { ...p.sidebarTools },
  };
}

export interface PreferencesState {
  preferences: Preferences | null;
  draft: Preferences;
  preferencesBusy: boolean;
  preferencesError: string;
  trayPreview: MenuBarPreview | null;
  startup: StartupSettings | null;
  startupBusy: boolean;
  startupError: string;
  launcher: LauncherSettings | null;
  launcherBusy: boolean;
  launcherError: string;
  alertError: string;
}

export function chargeManagementSwitch(prefs: Pick<PreferencesState, "preferences" | "draft" | "preferencesBusy">, chargeBusy = false) {
  const managed = !!prefs.preferences?.chargeManagement;
  const switching = !!prefs.preferencesBusy && prefs.draft.chargeManagement !== managed;
  const disabled = !prefs.preferences || chargeBusy || prefs.preferencesBusy;
  const hint = switching ? t("正在保存…") : managed ? t("关闭后恢复原充电上限。") : t("仅监测电池状态。开启后可设置充电上限或临时充满。");
  return { managed, switching, disabled, hint };
}

function isDirty(saved: Preferences | null, draft: Preferences): boolean {
  if (!saved) return false;
  return (
    draft.chargeManagement !== saved.chargeManagement ||
    alertKinds.some(kind => draft.alerts[kind] !== saved.alerts[kind]) ||
    draft.energyThreshold !== saved.energyThreshold ||
    draft.batteryIcon.style !== saved.batteryIcon.style ||
    draft.batteryIcon.showPercent !== saved.batteryIcon.showPercent ||
    draft.batteryIcon.lowPowerColor !== saved.batteryIcon.lowPowerColor ||
    draft.displayKeys !== saved.displayKeys ||
    draft.updateUseSystemProxy !== saved.updateUseSystemProxy ||
    draft.language !== saved.language ||
    draft.menuBarItems.length !== saved.menuBarItems.length ||
    draft.menuBarItems.some((item, i) => item !== saved.menuBarItems[i]) ||
    draft.sidebarTools.calculator !== saved.sidebarTools.calculator ||
    draft.sidebarTools.clipboard !== saved.sidebarTools.clipboard
  );
}

// A later edit can arrive while the native write is waiting for disk access; revert only submitted fields.
function rollbackFailedDraft(current: Preferences, saved: Preferences, pending: Preferences): Preferences {
  const next = clonePreferences(current);
  if (next.chargeManagement === pending.chargeManagement) next.chargeManagement = saved.chargeManagement;
  if (next.energyThreshold === pending.energyThreshold) next.energyThreshold = saved.energyThreshold;
  if (next.language === pending.language) next.language = saved.language;
  if (next.displayKeys === pending.displayKeys) next.displayKeys = saved.displayKeys;
  if (next.updateUseSystemProxy === pending.updateUseSystemProxy) next.updateUseSystemProxy = saved.updateUseSystemProxy;
  for (const key of alertKinds) {
    if (next.alerts[key] === pending.alerts[key]) next.alerts[key] = saved.alerts[key];
  }
  for (const key of ["calculator", "clipboard"] as const) {
    if (next.sidebarTools[key] === pending.sidebarTools[key]) next.sidebarTools[key] = saved.sidebarTools[key];
  }
  for (const key of ["style", "showPercent", "lowPowerColor"] as const) {
    if (next.batteryIcon[key] === pending.batteryIcon[key]) {
      next.batteryIcon = { ...next.batteryIcon, [key]: saved.batteryIcon[key] };
    }
  }
  const changed = menuBarChoices.map(([key]) => key).filter(key => next.menuBarItems.includes(key) !== pending.menuBarItems.includes(key));
  next.menuBarItems = changed.length
    ? menuBarChoices.map(([key]) => key).filter(key => (changed.includes(key) ? next.menuBarItems : saved.menuBarItems).includes(key))
    : [...saved.menuBarItems];
  return next;
}

export interface PreferencesPort {
  loadPreferences(): Promise<Preferences>;
  savePreferences(next: Preferences): Promise<Preferences>;
  menuBarPreview(items: string[], batteryIcon: Preferences["batteryIcon"]): Promise<MenuBarPreview>;
  alertError(): Promise<string>;
  startupSettings(): Promise<StartupSettings>;
  setOpenAtLogin(enabled: boolean): Promise<StartupSettings>;
  launcherSettings(): Promise<LauncherSettings>;
  setLauncher(enabled: boolean, files: boolean, shortcut: string): Promise<LauncherSettings>;
  setLauncherWeChat(enabled: boolean): Promise<LauncherSettings>;
  setLauncherAppearance(appearance: LauncherAppearance): Promise<LauncherSettings>;
  openShortcutSettings(): Promise<void>;
}

export interface PreferencesHooks {
  onChargePreferenceChange?: (event: { managementChanged: boolean; thresholdChanged: boolean; failed: boolean }) => void;
  onDisplayKeysSaved?: () => void;
  shouldRefreshTrayPreview?: () => boolean;
}

export function initialPreferencesState(overrides?: Partial<PreferencesState>): PreferencesState {
  const preferences = overrides?.preferences ?? null;
  const draft = overrides?.draft ? clonePreferences(overrides.draft) : preferences ? clonePreferences(preferences) : defaultPreferencesDraft();
  return {
    preferences,
    draft,
    preferencesBusy: false,
    preferencesError: "",
    trayPreview: null,
    startup: null,
    startupBusy: false,
    startupError: "",
    launcher: null,
    launcherBusy: false,
    launcherError: "",
    alertError: "",
    ...overrides,
    ...(overrides?.draft ? { draft } : preferences ? { draft } : {}),
  };
}

export function createPreferencesStore(port: PreferencesPort, initial?: Partial<PreferencesState>) {
  let state = initialPreferencesState(initial);
  let hooks: PreferencesHooks = {};
  const listeners = new Set<() => void>();
  let alertRequest = 0;
  let startupRequest = 0;
  let launcherRequest = 0;
  let trayPreviewRequest = 0;

  function set(patch: Partial<PreferencesState>) {
    state = { ...state, ...patch };
    listeners.forEach(listener => listener());
  }

  async function refreshTrayPreview() {
    const request = ++trayPreviewRequest;
    const preview = await port.menuBarPreview([...state.draft.menuBarItems], state.draft.batteryIcon).catch(() => null);
    const same = preview === state.trayPreview || (
      preview != null && state.trayPreview != null &&
      preview.text === state.trayPreview.text &&
      preview.image === state.trayPreview.image
    );
    if (request === trayPreviewRequest && !same) {
      set({ trayPreview: preview });
    }
  }

  // Settings save on every change; changes made while a save is in flight are picked up by the loop.
  async function saveLoop() {
    if (state.preferencesBusy || !isDirty(state.preferences, state.draft)) return;
    set({ preferencesBusy: true, preferencesError: "" });
    let displayKeysTouched = false;
    try {
      while (state.preferences && isDirty(state.preferences, state.draft)) {
        const saved = state.preferences;
        const pending = clonePreferences(state.draft);
        const managementChanged = pending.chargeManagement !== saved.chargeManagement;
        const thresholdChanged = pending.energyThreshold !== saved.energyThreshold;
        const displayKeysChanged = pending.displayKeys !== saved.displayKeys;
        try {
          const persisted = await port.savePreferences(pending);
          set({ preferences: persisted });
          if (displayKeysChanged) displayKeysTouched = true;
          if (managementChanged || thresholdChanged) {
            hooks.onChargePreferenceChange?.({ managementChanged, thresholdChanged, failed: false });
          }
        } catch (reason) {
          const rolledBack = rollbackFailedDraft(state.draft, saved, pending);
          const message = managementChanged
            ? t(pending.chargeManagement ? "充电管理未开启。{{error}}" : "充电管理未关闭。{{error}}", { error: String(reason) })
            : `${t("保存失败，设置已恢复：")}${String(reason)}${t("。请重试。")}`;
          set({ draft: rolledBack, preferencesError: message });
          if (managementChanged) {
            hooks.onChargePreferenceChange?.({ managementChanged: true, thresholdChanged: false, failed: true });
          }
        }
      }
    } finally {
      set({ preferencesBusy: false });
      if (displayKeysTouched) hooks.onDisplayKeysSaved?.();
      if (!hooks.shouldRefreshTrayPreview || hooks.shouldRefreshTrayPreview()) {
        void refreshTrayPreview();
      }
    }
  }

  function editDraft(updater: (draft: Preferences) => Preferences): Promise<void> {
    set({ draft: updater(clonePreferences(state.draft)) });
    return saveLoop();
  }

  const load = singleFlight(async () => {
    try {
      const preferences = await port.loadPreferences();
      set({ preferences, draft: clonePreferences(preferences), preferencesError: "" });
    } catch (reason) {
      set({ preferencesError: `${t("无法读取设置：")}${String(reason)}` });
    }
    if (state.preferences && (!hooks.shouldRefreshTrayPreview || hooks.shouldRefreshTrayPreview())) {
      void refreshTrayPreview();
    }
  });

  async function loadAlertError() {
    const request = ++alertRequest;
    const status = await port.alertError().catch(() => "unavailable");
    if (request !== alertRequest) return;
    if (status !== state.alertError) set({ alertError: status });
  }

  function setAlertError(status: string) {
    alertRequest++;
    if (status !== state.alertError) set({ alertError: status });
  }

  async function loadStartup() {
    if (state.startupBusy) return;
    const request = ++startupRequest;
    try {
      const startup = await port.startupSettings();
      if (request !== startupRequest) return;
      set({ startup, startupError: "" });
    } catch (reason) {
      if (request !== startupRequest) return;
      set({ startup: null, startupError: `${t("无法读取设置：")}${String(reason)}` });
    }
  }

  async function toggleStartup() {
    if (state.startupBusy || !state.startup?.available) return;
    startupRequest++;
    set({ startupBusy: true, startupError: "" });
    try {
      const startup = await port.setOpenAtLogin(!state.startup.enabled);
      set({ startup });
    } catch (reason) {
      set({ startupError: `${t("无法设置开机自启动：")}${String(reason)}` });
    } finally {
      set({ startupBusy: false });
    }
  }

  async function loadLauncher() {
    if (state.launcherBusy) return;
    const request = ++launcherRequest;
    try {
      const launcher = await port.launcherSettings();
      if (request !== launcherRequest) return;
      set({ launcher, launcherError: "" });
    } catch (reason) {
      if (request !== launcherRequest) return;
      set({ launcherError: `${t("无法读取设置：")}${String(reason)}` });
    }
  }

  async function runLauncherWrite(write: () => Promise<LauncherSettings>) {
    if (state.launcherBusy) return;
    launcherRequest++;
    set({ launcherBusy: true, launcherError: "" });
    try {
      const launcher = await write();
      set({ launcher });
    } catch (reason) {
      set({ launcherError: `${t("无法设置启动器：")}${String(reason)}` });
    } finally {
      set({ launcherBusy: false });
    }
  }

  return {
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    get: () => state,
    configureHooks(next: PreferencesHooks) { hooks = next; },
    load,
    loadAlertError,
    setAlertError,
    loadStartup,
    loadLauncher,
    loadStatus: () => Promise.all([loadAlertError(), loadStartup()]),
    refreshTrayPreview,
    setLanguage(language: Language) {
      return editDraft(draft => ({ ...draft, language }));
    },
    toggleAlert(kind: AlertKind) {
      return editDraft(draft => ({ ...draft, alerts: { ...draft.alerts, [kind]: !draft.alerts[kind] } }));
    },
    toggleMenuBarMetric(metric: string) {
      return editDraft(draft => {
        const selected = new Set(draft.menuBarItems);
        if (selected.has(metric)) selected.delete(metric);
        else selected.add(metric);
        return { ...draft, menuBarItems: menuBarChoices.map(([id]) => id).filter(id => selected.has(id)) };
      });
    },
    setBatteryIcon(patch: Partial<Preferences["batteryIcon"]>) {
      return editDraft(draft => ({ ...draft, batteryIcon: { ...draft.batteryIcon, ...patch } }));
    },
    toggleSidebarTool(tool: keyof Preferences["sidebarTools"]) {
      return editDraft(draft => ({ ...draft, sidebarTools: { ...draft.sidebarTools, [tool]: !draft.sidebarTools[tool] } }));
    },
    toggleUpdateProxy() {
      return editDraft(draft => ({ ...draft, updateUseSystemProxy: !draft.updateUseSystemProxy }));
    },
    toggleDisplayKeys() {
      return editDraft(draft => ({ ...draft, displayKeys: !draft.displayKeys }));
    },
    setEnergyThreshold(level: number) {
      return editDraft(draft => ({ ...draft, energyThreshold: level }));
    },
    toggleChargeManagement(chargeBusy = false) {
      if (!state.preferences || chargeBusy || state.preferencesBusy) return Promise.resolve();
      const next = !state.preferences.chargeManagement;
      return editDraft(draft => ({ ...draft, chargeManagement: next }));
    },
    toggleStartup,
    setLauncher(enabled: boolean, files: boolean, shortcut: string) {
      return runLauncherWrite(() => port.setLauncher(enabled, files, shortcut));
    },
    toggleLauncherWeChat() {
      if (!state.launcher) return Promise.resolve();
      return runLauncherWrite(() => port.setLauncherWeChat(!state.launcher!.weChat));
    },
    setLauncherAppearance(appearance: LauncherAppearance) {
      return runLauncherWrite(() => port.setLauncherAppearance(appearance));
    },
    async openShortcutSettings() {
      try {
        await port.openShortcutSettings();
      } catch (reason) {
        set({ launcherError: String(reason) });
      }
    },
  };
}

export type PreferencesStore = ReturnType<typeof createPreferencesStore>;

const mygoPreferencesPort: PreferencesPort = {
  loadPreferences: () => PreferencesIPC.preferences(),
  savePreferences: next => PreferencesIPC.savePreferences(next),
  menuBarPreview: (items, batteryIcon) => PreferencesIPC.menuBarPreview(items, batteryIcon),
  alertError: () => System.alertError(),
  startupSettings: () => PreferencesIPC.startupSettings(),
  setOpenAtLogin: enabled => PreferencesIPC.setOpenAtLogin(enabled),
  launcherSettings: () => Launcher.launcherSettings(),
  setLauncher: (enabled, files, shortcut) => Launcher.setLauncher(enabled, files, shortcut),
  setLauncherWeChat: enabled => Launcher.setLauncherWeChat(enabled),
  setLauncherAppearance: appearance => Launcher.setLauncherAppearance(appearance),
  openShortcutSettings: () => Launcher.openShortcutSettings(),
};

export const preferencesStore = createPreferencesStore(mygoPreferencesPort);
