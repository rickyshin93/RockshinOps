import { createRoot, type Root } from "react-dom/client";
import { createElement, lazy, Suspense } from "react";
import { I18nextProvider } from "react-i18next";
import type { CalculatorImport } from "./calculator-view";
import { i18n, type Language } from "./i18n";
import type { LauncherAppearance } from "./mygo";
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
let launcherKey = "";
let settingsKey = "";
export type CalculatorDraft = { expression: string; rowIDs?: readonly string[]; imports: CalculatorImport[]; finishImport: (request: CalculatorImport) => boolean };

export function renderReactPage(container: HTMLElement, state: ViewState, onLanguage: (language: Language) => void, openDiskAccess: () => void, onLauncherShortcut: (shortcut: string) => void, onLauncherAppearance: (appearance: LauncherAppearance) => void, calculatorDraft: CalculatorDraft, hasClipboardHistory: boolean): void {
  if (!root) { container.replaceChildren(); root = createRoot(container); }
  const isMacOS = state.info?.machine.platform === "darwin";
  if (state.page === "menubar") {
    cleanupProps = null;
    calculatorProps = null;
    launcherKey = "";
    settingsKey = "";
    const props = { isMacOS, refreshSeconds: state.info?.refreshSeconds ?? 2 };
    if (props.isMacOS !== menuProps?.isMacOS || props.refreshSeconds !== menuProps?.refreshSeconds) {
      root.render(wrap(createElement(MenuBarView, props)));
      menuProps = props;
    }
  } else if (state.page === "cleanup") {
    menuProps = null;
    calculatorProps = null;
    launcherKey = "";
    settingsKey = "";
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
    settingsKey = "";
    const nextKey = JSON.stringify([i18n.language, isMacOS, state.launcher, state.launcherBusy, state.launcherError]);
    if (nextKey !== launcherKey) {
      root.render(wrap(createElement(LauncherSettingsView, { state, isMacOS, onLauncherShortcut, onLauncherAppearance })));
      launcherKey = nextKey;
    }
  } else if (state.page === "calculator") {
    menuProps = null;
    cleanupProps = null;
    launcherKey = "";
    settingsKey = "";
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
    launcherKey = "";
    const battery = state.snapshot?.battery;
    const hasPowerReading = !!battery?.present && !battery.error && battery.watts != null;
    const version = state.info?.version ?? "";
    const localUpdates = state.info?.localUpdates ?? false;
    const nextKey = JSON.stringify([
      i18n.language, isMacOS, version, localUpdates, hasClipboardHistory, hasPowerReading,
      state.preferences, state.preferencesBusy, state.preferencesError,
      state.alertDraft, state.alertError, state.displayKeysDraft, state.updateProxyDraft,
      state.menuBarDraft, state.languageDraft, state.sidebarToolsDraft,
      state.startup, state.startupBusy, state.startupError, state.trayPreview,
    ]);
    if (nextKey !== settingsKey) {
      root.render(wrap(createElement(SettingsView, { state, version, localUpdates, isMacOS, onLanguage, hasClipboardHistory, hasPowerReading })));
      settingsKey = nextKey;
    }
  }
}

export function unmountReactPage(): void {
  root?.unmount(); root = null; menuProps = null; cleanupProps = null; calculatorProps = null; launcherKey = ""; settingsKey = "";
}
