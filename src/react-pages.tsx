import { createRoot, type Root } from "react-dom/client";
import { createElement, lazy, Suspense } from "react";
import { I18nextProvider } from "react-i18next";
import type { CalculatorImport } from "./calculator-view";
import { i18n } from "./i18n";
import { hasBatteryPowerReading, type ViewState } from "./views";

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
let launcherProps: { language: string; isMacOS: boolean } | null = null;
let settingsProps: {
  language: string; isMacOS: boolean; version: string; localUpdates: boolean;
  hasClipboardHistory: boolean; hasBattery: boolean; hasPowerReading: boolean;
  care: ViewState["care"]; careReadError: ViewState["careReadError"]; chargeBusy: ViewState["chargeBusy"];
} | null = null;

export type CalculatorDraft = { expression: string; rowIDs?: readonly string[]; imports: CalculatorImport[]; finishImport: (request: CalculatorImport) => boolean };

export interface ReactPageCallbacks {
  openDiskAccess: () => void;
  openChargeSettings: () => void;
  checkUpdates: () => void;
}

export function renderReactPage(container: HTMLElement, state: ViewState, callbacks: ReactPageCallbacks, calculatorDraft: CalculatorDraft, hasClipboardHistory: boolean): void {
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
        root.render(wrap(createElement(CleanupView, { volume: disk.volume, capacityError: disk.capacityError, isMacOS, openDiskAccess: callbacks.openDiskAccess, targets })));
        cleanupProps = next;
      }
    }
  } else if (state.page === "launcher") {
    menuProps = null;
    cleanupProps = null;
    calculatorProps = null;
    settingsProps = null;
    const next = { language: i18n.language, isMacOS };
    if (!launcherProps || launcherProps.language !== next.language || launcherProps.isMacOS !== next.isMacOS) {
      root.render(wrap(createElement(LauncherSettingsView, { isMacOS })));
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
    const hasPowerReading = hasBatteryPowerReading(battery);
    const version = state.info?.version ?? "";
    const localUpdates = state.info?.localUpdates ?? false;
    const next = {
      language: i18n.language, isMacOS, version, localUpdates, hasClipboardHistory, hasBattery, hasPowerReading,
      care: state.care, careReadError: state.careReadError, chargeBusy: state.chargeBusy,
    };
    const p = settingsProps;
    const changed = !p
      || p.language !== next.language || p.isMacOS !== next.isMacOS || p.version !== next.version
      || p.localUpdates !== next.localUpdates || p.hasClipboardHistory !== next.hasClipboardHistory
      || p.hasPowerReading !== next.hasPowerReading || p.hasBattery !== next.hasBattery
      || p.care !== next.care || p.careReadError !== next.careReadError || p.chargeBusy !== next.chargeBusy;
    if (changed) {
      root.render(wrap(createElement(SettingsView, {
        care: { care: state.care, careReadError: state.careReadError, chargeBusy: state.chargeBusy },
        version, localUpdates, isMacOS, hasClipboardHistory, hasBattery, hasPowerReading,
        onOpenChargeSettings: callbacks.openChargeSettings,
        onCheckUpdates: callbacks.checkUpdates,
      })));
      settingsProps = next;
    }
  }
}

export function unmountReactPage(): void {
  root?.unmount(); root = null; menuProps = null; cleanupProps = null; calculatorProps = null; launcherProps = null; settingsProps = null;
}
