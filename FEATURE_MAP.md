# RockshinOps desktop

The main WebView uses `#navigation [data-page]` to select a page. `src/main.ts` coordinates the page shell via `src/page-registry.ts` and `src/preferences-store.ts`, `src/views.ts` renders live views, and `src/react-pages.tsx` lazily loads React pages. The main scroller is `#content-scroll`.

| Area | Entry | Core modules |
| --- | --- | --- |
| Overview | `overview`, `.metric-card[data-page]` | `src/views.ts`, `src/charts.ts`, `internal/metrics/` |
| Hardware history | `cpu`, `memory`, `gpu`, `disk`, `network`, `energy`, `sensors` · `[data-range]`, `[data-peak]`, `[data-action=pause]` | `src/charts.ts`, `src/history.ts`, `src/chart-inspection.ts`, `src/sensors-view.ts` |
| Low Power Mode | macOS menu bar battery → `/battery.html` → `[data-action="toggle-battery-low-power"]` on battery, including when charging controls are off. `[data-action="enable-power-helper"]` requires an explicit click. A pending charge restore stays below the meter. Energy → `[data-action="remove-charge-helper"]` works independently of charging controls. | `src/battery-popup.ts`, `src/battery-care.ts`, `battery_tray.go`, `internal/battery/`, `native/charge-helper/PowerMode.h` |
| Battery care | `settings` → General → `[data-action="open-charge-settings"]` shows status and focuses `energy` → `#charge-management`. Only this card has `[data-action="toggle-charge-management"]`, off by default. Enabling shows the tray command and shares `[data-charge-input]` and `[data-charge]` with the popup for custom limits, top-up and resume. Includes presets, Restore, helper setup/repair (`[data-action="enable-charge-helper"]`), one-time macOS 27 approval for an unreachable helper (`[data-charge="authorize"]`), and `[data-energy-threshold]` for Low/Medium/High. `settings` → `[data-metric="battery"]` → `#battery-style-trigger`, `[data-action="toggle-battery-percent"]`, `[data-action="toggle-low-power-color"]`. macOS `rockshinops.charge` or tray → Charging controls… → `/battery.html`, `[data-charge-input]` (release or type to apply, hold the panel background to select), `.power-flow` (split/merge by watts), `.charge-activity` (SystemStats apps), `[data-action="charge-options"]` → `#charge-management` | `battery_tray.go`, `internal/battery/`, `internal/tray/`, `internal/trayimage/`, `src/settings-view.tsx`, `src/battery-popup.ts`, `src/battery-care.ts`, `src/charge-controller.ts`, `native/charge-helper/`, `scripts/charge-helper.sh`, `alerts.go`, `internal/metrics/native_darwin.c` |
| Processes and apps | `processes`, `apps`, `#search` | `src/views.ts`, `src/table-window.ts`, `src/app-uninstall.ts`, `process_control.go`, `internal/storage/` |
| Connections and developer ports | `connections`, `[data-connection-mode=ports]` | `src/connections.ts`, `src/ports-controller.ts`, `src/ports-view.ts`, `ports.go` |
| Wi-Fi, Bluetooth, sound | `devices` | `src/devices-controller.ts`, `src/devices-view.ts`, `internal/devices/` |
| External displays (macOS) | `devices` → `[data-display-keys]`, `[data-display-control]` | `src/devices-controller.ts`, `src/devices-view.ts`, `internal/devices/`, `internal/displays/` |
| Quick Cleanup, space and trash | `cleanup` | `src/cleanup-view.tsx`, `src/cleanup-store.ts`, `src/space-view.tsx`, `src/space-store.ts`, `internal/storage/` |
| Menu bar and native tray | `menubar`, `.menu-strip[data-section="visible"] [data-toggle]` for the expand arrow, native status item | `src/menu-bar-view.tsx`, `src/menu-bar-layout.ts`, `internal/menubar/` (`engine.go`, `layout.go`, `*_darwin.m`), `internal/tray/`, `desktop_tray.go`, `desktop.go` |
| Keep Awake (macOS) | Tray → Keep Awake → Automatic Sessions… or Keep Awake with Lid Closed… during a session. End Current Session in either menu. | `keep_awake.go`, `keep_awake_rules.go`, `keep_awake_darwin.go`, `keep_awake_darwin.m`, `keep_awake_lid*.go` |
| Launcher | `launcher` settings, shortcut opens `launcher.html`, `#launcher-input`, `[data-kind]`, Enter confirms, Esc cancels | `src/launcher.ts`, `internal/launcher/`, `internal/fileindex/` |
| Clipboard and calculator | `clipboard`, Launcher ⌘4, `[data-clipboard-paste]`, `[data-clipboard-plain]`, `calculator` | `src/clipboard-controller.ts`, `src/clipboard-view.ts`, `src/calculator-view.tsx`, `internal/clipboard/`, `internal/calculator/` |
| Machine and preferences | `about`, `settings` | `src/views.ts`, `src/preferences-store.ts`, `src/settings-view.tsx`, `internal/prefs/` |
| Silent alerts | `settings` → `#alerts-title`, `[data-action^="toggle-alert-"]` for CPU, disk and battery drain, plus `charged` and `batteryHeat` on Macs with a battery | `src/settings-view.tsx`, `alerts.go`, `internal/metrics/monitor.go`, `rockshinops.json` |
| Updates and relaunch | RockshinOps menu → Check for Updates… | `main.go`, `update_manager.go`, `update_text.go`, `update_progress_darwin.go`, `update_progress_darwin.m`, `update_progress_other.go` |

Run `bun run verify:browser` for the main navigation and both auxiliary windows, or select entries with `bun run verify:browser cpu menubar launcher-panel battery-panel`. Use `bun run check:ui` to check the page registry, MyGo imports, layout and translations. `bun run verify` combines these checks, frontend type checking, browser interactions, focused Go tests and native checks on macOS.

On macOS run `bun run verify:native` for AppKit status items, Carbon hotkeys, update progress and cancellation, and the main and Launcher window lifecycle after a canceled quit. The isolated process uses transparent, nonactivating windows and local hotkey events. Verify physical input and the installed desktop separately.

For an explicit foreground run use `bun run verify:installed` on macOS. It checks the installed Launcher shortcut, keyboard focus and the actual Dock item with `scripts/verify/installed.swift`. A closed app without a Dock tile uses Launch Services for the separate reopen check. Use `--launcher`, `--focus` or `--dock` for one scenario. See README for `--candidate` and the pinned Dock case.

Run the desktop with `bun run dev`. Check chart and sensor behavior with `bun test tests/charts.test.ts tests/history.test.ts tests/sensors.test.ts`. Full local verification on Apple Silicon uses `bun run test:go`, `bun run test:web`, `bun run typecheck`, `bun run build:web` and `sh scripts/mygo.sh build -platform darwin/arm64`.

Check battery care with `bun run verify:browser energy battery-panel settings`, `sh scripts/go.sh test -race . -run 'Battery|Charge|SMC|AppEnergy|Preferences' -count=1` and `bun test tests/battery-care.test.ts tests/battery-popup.test.ts tests/metrics-view.test.ts tests/i18n.test.ts tests/settings-alerts.test.tsx`. These tests use simulated batteries, including the native helper and one-shot script. `bun run build:local` verifies both app and helper signatures. Check approval, repeated writes, idle exit and removal on an installed, approved build. Verify Low Power Mode against `pmset -g custom` on authorized hardware. Check the adapter mode stays unchanged, external changes sync and charging, unplug, wake and Quit behave as expected.

Check Keep Awake with `sh scripts/go.sh test . -run "Awake|IdleSleepAssertion|Lid" -count=1`. Lid tests substitute an in-memory power setting. For device acceptance, inspect `pmset -g assertions` and `pmset -g` before and after ending a session, including while the main window is hidden.

Check live filename updates with `sh scripts/go.sh test . ./internal/fileindex -run "LauncherLive|LauncherWatch|LauncherResume|LauncherClipboardEnds|RefreshBatch|RefreshReplaced" -count=1` and `bun run verify:browser launcher launcher-panel`.

Check Launcher and Clipboard with `sh scripts/go.sh test . -run "Launcher|Clipboard" -count=1` and `bun test tests/clipboard-actions.test.ts tests/launcher-settings.test.tsx tests/i18n.test.ts`. Verify actual focus handoff in an isolated macOS editor separately.

Check external displays with `sh scripts/go.sh test -race ./internal/displays` on macOS and `bun test tests/devices.test.ts tests/i18n.test.ts`. Verify physical keys, DDC/CI readback and audio routing on an attached monitor separately.

Check silent alerts with `sh scripts/go.sh test -race . ./internal/metrics -run 'Alert|BackgroundMode' -count=1` and `bun test tests/settings-alerts.test.tsx tests/i18n.test.ts`. Verify notification permission and delivery with a packaged app separately.
