---
status: accepted
---

# Preserve Hybrid DOM/Lazy-React Rendering Behind Framework-Free Stores and a Page Seam

RockshinOps keeps its initial JS bundle around 213 kB by rendering high-frequency monitoring views and Launcher in plain DOM while lazy-loading React (~249 kB) on first navigation to forms. Rather than migrating all views to React (regressing startup memory and page-switch latency documented in `docs/performance.md`), we eliminate cross-seam leakage by placing shared Preferences state in a zero-React external store and giving imperative pages (`Devices`, `Clipboard`, `Ports`) a single Page lifecycle seam in `src/main.ts`.

## Consequences

- React forms subscribe to the same framework-free stores via `useSyncExternalStore`, eliminating the 28-field shallow-diff bridge in `src/react-pages.tsx` and DOM `data-action` click leaks into `src/main.ts`.
- High-frequency telemetry tables and Launcher retain zero React overhead and their verified performance characteristics.
