import { createRoot, type Root } from "react-dom/client";
import { createElement, lazy, Suspense } from "react";
import { I18nextProvider } from "react-i18next";
import type { CalculatorImport } from "./calculator-view";
import { i18n, type Language } from "./i18n";
import type { LauncherAppearance } from "./mygo";
import { alertKinds } from "./settings";
import type { ViewState } from "./views";

const LauncherSettingsView = lazy(() => import("./launcher-settings-view").then(m => ({ default: m.LauncherSettingsView })));
const CalculatorView = lazy(() => import("./calculator-view").then(m => ({ default: m.CalculatorView })));
const SettingsView = lazy(() => import("./settings-view").then(m => ({ default: m.SettingsView })));
const MenuBarView = lazy(() => import("./menu-bar-view").then(m => ({ default: m.MenuBarView })));
const CleanupView = lazy(() => import("./cleanup-view").then(m => ({ default: m.CleanupView })));

function wrap(element: ReturnType<typeof createElement>) {
  return createElement(I18nextProvider, { i18n }, createElement(Suspense, { fallback: null }, element));
}

let root: Root | null = null;
let calculatorOwner: Root | null = null;
let menuProps: { isMacOS: boolean; refreshSeconds: number } | null = null;
let cleanupProps: { available: number; total: number; capacityError: string; isMacOS: boolean; language: string; targets: unknown } | null = null;
let calculatorProps: { incoming: CalculatorImport | undefined; language: string } | null = null;
let launcherProps: { language: string; isMacOS: boolean; launcher: unknown; busy: boolean; error: string } | null = null;
let settingsProps: {
  language: string; isMacOS: boolean; version: string; localUpdates: boolean;
  hasClipboardHistory: boolean; hasBattery: boolean; hasPowerReading: boolean;
  chargeManagementDraft: boolean; care: ViewState["care"]; careReadError: ViewState["careReadError"];
  preferences: unknown; preferencesBusy: boolean; preferencesError: string;
  alerts: ViewState["alertDraft"]; alertError: string;
  displayKeysDraft: boolean; updateProxyDraft: boolean;
  batteryIconDraft: ViewState["batteryIconDraft"]; menuBarDraft: readonly string[]; languageDraft: string;
  sidebarCalc: boolean; sidebarClip: boolean;
  startup: unknown; startupBusy: boolean; startupError: string; trayPreview: unknown;
} | null = null;

function sameStringArray(a: readonly string[], b: readonly string[]): boolean {
  if (a === b) return true;
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
  return true;
}
export type CalculatorDraft = { expression: string; rowIDs?: readonly string[]; imports: CalculatorImport[]; finishImport: (request: CalculatorImport) => boolean };

export function renderReactPage(container: HTMLElement, state: ViewState, onLanguage: (language: Language) => void, openDiskAccess: () => void, onLauncherShortcut: (shortcut: string) => void, onLauncherAppearance: (appearance: LauncherAppearance) => void, calculatorDraft: CalculatorDraft, hasClipboardHistory: boolean): void {
  if (!root) { container.replaceChildren(); root = createRoot(container); }
  const isMacOS = state.info?.machine.platform === "darwin";
  if (state.page === "menubar") {
    cleanupProps = null;
    calculatorProps = null;
    launcherProps = null;
    settingsProps = null;
    const props = { isMacOS, refreshSeconds: state.info?.refreshSeconds ?? 2 };
    if (props.isMacOS !== menuProps?.isMacOS || props.refreshSeconds !== menuProps?.refreshSeconds) {
      root.render(wrap(createElement(MenuBarView, props)));
      menuProps = props;
    }
  } else if (state.page === "cleanup") {
    menuProps = null;
    calculatorProps = null;
    launcherProps = null;
    settingsProps = null;
    const disk = state.snapshot?.disk;
    const targets = state.info?.scanTargets ?? [];
    if (disk) {
      const next = { available: disk.volume.available, total: disk.volume.total, capacityError: disk.capacityError, isMacOS, language: i18n.language, targets };
      if (!cleanupProps || cleanupProps.available !== next.available || cleanupProps.total !== next.total || cleanupProps.capacityError !== next.capacityError || cleanupProps.isMacOS !== next.isMacOS || cleanupProps.language !== next.language || cleanupProps.targets !== next.targets) {
        root.render(wrap(createElement(CleanupView, { volume: disk.volume, capacityError: disk.capacityError, isMacOS, openDiskAccess, targets })));
        cleanupProps = next;
      }
    }
  } else if (state.page === "launcher") {
    menuProps = null;
    cleanupProps = null;
    calculatorProps = null;
    settingsProps = null;
    const next = { language: i18n.language, isMacOS, launcher: state.launcher, busy: state.launcherBusy, error: state.launcherError };
    if (!launcherProps || launcherProps.language !== next.language || launcherProps.isMacOS !== next.isMacOS || launcherProps.launcher !== next.launcher || launcherProps.busy !== next.busy || launcherProps.error !== next.error) {
      root.render(wrap(createElement(LauncherSettingsView, { state, isMacOS, onLauncherShortcut, onLauncherAppearance })));
      launcherProps = next;
    }
  } else if (state.page === "calculator") {
    menuProps = null;
    cleanupProps = null;
    launcherProps = null;
    settingsProps = null;
    const next = { incoming: calculatorDraft.imports[0], language: i18n.language };
    if (!calculatorProps || calculatorProps.incoming !== next.incoming || calculatorProps.language !== next.language) {
      const owner = root;
      calculatorOwner = owner;
      root.render(wrap(createElement(CalculatorView, {
        initialExpression: calculatorDraft.expression,
        initialRowIDs: calculatorDraft.rowIDs,
        incoming: next.incoming,
        onImportHandled: calculatorDraft.finishImport,
        onEdit: (expression, rowIDs) => {
          if (calculatorOwner !== owner) return;
          calculatorDraft.expression = expression;
          calculatorDraft.rowIDs = expression.includes("#") ? rowIDs : undefined;
        },
      })));
      calculatorProps = next;
    }
  } else {
    menuProps = null;
    cleanupProps = null;
    calculatorProps = null;
    launcherProps = null;
    const battery = state.snapshot?.battery;
    const hasBattery = !!battery?.present;
    const hasPowerReading = !!battery?.present && !battery.error && battery.watts != null;
    const version = state.info?.version ?? "";
    const localUpdates = state.info?.localUpdates ?? false;
    const next = {
      language: i18n.language, isMacOS, version, localUpdates, hasClipboardHistory, hasBattery, hasPowerReading,
      chargeManagementDraft: state.chargeManagementDraft, care: state.care, careReadError: state.careReadError,
      preferences: state.preferences, preferencesBusy: state.preferencesBusy, preferencesError: state.preferencesError,
      alerts: { ...state.alertDraft }, alertError: state.alertError,
      displayKeysDraft: state.displayKeysDraft, updateProxyDraft: state.updateProxyDraft,
      batteryIconDraft: state.batteryIconDraft, menuBarDraft: [...state.menuBarDraft], languageDraft: state.languageDraft,
      sidebarCalc: state.sidebarToolsDraft.calculator, sidebarClip: state.sidebarToolsDraft.clipboard,
      startup: state.startup, startupBusy: state.startupBusy, startupError: state.startupError, trayPreview: state.trayPreview,
    };
    const p = settingsProps;
    const changed = !p
      || p.language !== next.language || p.isMacOS !== next.isMacOS || p.version !== next.version
      || p.localUpdates !== next.localUpdates || p.hasClipboardHistory !== next.hasClipboardHistory || p.hasPowerReading !== next.hasPowerReading
      || p.hasBattery !== next.hasBattery || p.chargeManagementDraft !== next.chargeManagementDraft || p.care !== next.care || p.careReadError !== next.careReadError
      || p.preferences !== next.preferences || p.preferencesBusy !== next.preferencesBusy || p.preferencesError !== next.preferencesError
      || alertKinds.some(kind => p.alerts[kind] !== next.alerts[kind]) || p.alertError !== next.alertError
      || p.displayKeysDraft !== next.displayKeysDraft || p.updateProxyDraft !== next.updateProxyDraft
      || p.batteryIconDraft !== next.batteryIconDraft || !sameStringArray(p.menuBarDraft, next.menuBarDraft) || p.languageDraft !== next.languageDraft
      || p.sidebarCalc !== next.sidebarCalc || p.sidebarClip !== next.sidebarClip
      || p.startup !== next.startup || p.startupBusy !== next.startupBusy || p.startupError !== next.startupError || p.trayPreview !== next.trayPreview;
    if (changed) {
      root.render(wrap(createElement(SettingsView, { state, version, localUpdates, isMacOS, onLanguage, hasClipboardHistory, hasBattery, hasPowerReading })));
      settingsProps = next;
    }
  }
}

export function unmountReactPage(): void {
  root?.unmount(); root = null; menuProps = null; cleanupProps = null; calculatorProps = null; launcherProps = null; settingsProps = null;
}
