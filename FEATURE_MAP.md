# RockshinOps desktop

The main WebView uses `#navigation [data-page]` to select a page. `src/main.ts` handles events, `src/views.ts` renders live views and `src/react-pages.tsx` loads React pages. The main scroller is `#content-scroll`.

| Area | Entry | Core modules |
| --- | --- | --- |
| Overview | `overview`, `.metric-card[data-page]` | `src/views.ts`, `src/charts.ts`, `internal/metrics/` |
| Hardware history | `cpu`, `memory`, `gpu`, `disk`, `network`, `energy`, `sensors` · `[data-range]`, `[data-peak]`, `[data-action=pause]` | `src/charts.ts`, `src/history.ts`, `src/chart-inspection.ts`, `src/sensors-view.ts` |
| Processes and apps | `processes`, `apps`, `#search` | `src/views.ts`, `src/table-window.ts`, `src/app-uninstall.ts`, `process_control.go` |
| Connections and developer ports | `connections`, `[data-connection-mode=ports]` | `src/connections.ts`, `src/ports-view.ts`, `ports.go` |
| Wi-Fi, Bluetooth, sound | `devices` | `src/devices-view.ts`, `device_connectivity.go` |
| Quick Cleanup, space and trash | `cleanup` | `src/cleanup-view.tsx`, `src/space-view.tsx`, `cleanup.go`, `space.go` |
| Menu bar and native tray | `menubar`, native status item | `src/menu-bar-view.tsx`, `menu_bar.go`, `tray_publisher.go`, `main.go` |
| Launcher | `launcher` settings, shortcut opens `launcher.html` | `src/launcher.ts`, `launcher.go`, `internal/fileindex/` |
| Clipboard and calculator | `clipboard`, `calculator` | `src/clipboard-view.ts`, `src/calculator-view.tsx`, `clipboard_history.go`, `calculator.go` |
| Machine and preferences | `about`, `settings` | `src/views.ts`, `src/settings-view.tsx`, `preferences.go` |

Run the desktop with `bun run dev`. Check chart and sensor behavior with `bun test tests/charts.test.ts tests/history.test.ts tests/sensors.test.ts`. Full local verification on Apple Silicon uses `bun run test:go`, `bun run test:web`, `bun run typecheck`, `bun run build:web` and `sh scripts/mygo.sh build -platform darwin/arm64`. Inspect the packaged app's live tray and close/reopen separately.
