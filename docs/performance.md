# Performance work — 2026-10-29

Sampling intervals and metric definitions are unchanged. The frontend still consumes native Go samples; missing metrics and sleep/reset gaps remain explicit.

## First pass

- Native sampling uses a separate lock from published snapshots. Current metrics, processes and history remain readable while a collector is busy; settings no longer share the sampling lock.
- Process rankings and app aggregation are recomputed only when the process sample changes. Snapshots expose that sample timestamp so the frontend can avoid fetching an unchanged process list.
- macOS process conversion reads C records in place rather than copying each large record onto the Go heap. Returned strings and values remain owned by Go.
- Bootstrap reuses an available native snapshot. Regular history updates request only samples newer than the last accepted timestamp; retention and gaps are preserved. Hidden views skip history requests and catch up on visibility changes. Updates arriving during a request coalesce to the newest snapshot.
- Sidebar selection stays independent. Page renders are batched per animation frame. Live metric pages and inspection tables patch changed DOM nodes; process rows keep their identity across sorting and use a longest ordered subsequence to minimize moves. React forms retain their separate renderer.
- Chart timestamps are parsed once per immutable sample. Connection sorting reuses an Intl.Collator, empty queries avoid search-string construction, and connection row labels are translated once per render.
- React settings/menu-bar code is split out of the initial script. This first pass preloaded it during startup idle time; the runtime-memory follow-up below now loads forms on first navigation while retaining process/connection preloads.
- The native tray renderer retains one successful PNG for unchanged symbols and displayed values. Changed values redraw; rendering errors are not cached.

## First-pass measurements

Local Apple M4 Pro. These are component measurements, not a claim about every native click or whole-app CPU usage. Native process counts and machine load can vary. Browser results use synthetic but fully rendered 850-process / 1,000-connection / 1,800-history fixtures and the actual view code.

| Measurement | Before | After |
| --- | ---: | ---: |
| Go allocation per native process collection | 3,311,022 B | 183,735 B |
| Native process collection (one benchmark run) | 4.21 ms | 3.68 ms |
| Derived monitor work between process samples, native reads stubbed | 44.2 µs / 158,897 B | 0.111 µs / 8 B |
| History JSON, 1,800 retained samples / one new sample | 291,601 B | 163 B |
| 1,500 connection host sort, Bun fixture | 14.50 ms | 2.34 ms |
| Six dot charts over one hour of samples, Bun fixture | 1.20 ms | 0.39 ms |
| Two line charts, Bun fixture | 0.38 ms | 0.09 ms |
| Repeated identical native tray PNG | 441.5 µs / 4,968 B | 0.0075 µs / 0 B |
| Initial JavaScript | approximately 445 KiB | 210.66 kB (205.7 KiB) |

The 248.99 kB settings/menu-bar chunk is still loaded, but after the first screen; this reduces the startup critical path, not total script bytes. The second pass below adds table virtualization; no result guarantees 60 fps under every workload.

## Second pass: page switching and collection

- Processes and Connections retain their DOM and scroll position between visits. Their tables render the visible rows plus one viewport on either side, while search and sorting still operate on the complete snapshot. Row positions, selection details and keyboard scrolling remain available.
- Table markup is reused when its snapshot, filtering, sorting, language, selection and visible window are unchanged. Other pages retain their original mount lifecycle.
- Process and connection reads have independent in-flight requests. A slow connection collection no longer delays metric/history rendering or process refresh. Hiding the window during a history request now queues a catch-up render for return to the foreground.
- Process sampling retains only previous counters, rather than full process records, and allocates the next result list once. Connection parsing streams fields instead of allocating a complete split array.
- On macOS, lsof enumeration runs concurrently with nettop's two-sample measurement. Cancellation waits for the child collector to exit. The one-second rate measurement, unavailable states and metric definitions are unchanged.

| Second-pass measurement | Before | After |
| --- | ---: | ---: |
| Actual browser navigation: click to destination content plus next frame, mean of 10 warm switches | 230.82 ms | 33.33 ms |
| Same navigation test, slowest measured switch | 342.80 ms | 34.20 ms |
| Synchronous sidebar click handler, maximum | 0.20 ms | 0.30 ms |
| Process rows mounted at the end of that fixture | 850 | 66 |
| Warm table DOM insertion/layout component, mean | 84.17 ms | 4.85 ms |
| Unchanged process table markup, mean | 0.493 ms | 0.009 ms |
| Unchanged connection table markup, mean | 1.386 ms | <0.01 ms |
| Process bookkeeping for 850 records, native reads stubbed | 90.59 µs / 514,522 B / 865 allocations | 34.99 µs / 196,697 B / 5 allocations |
| Parsing 1,500 connections | 432.85 µs / 1,146,853 B | 295.72 µs / 851,941 B |
| Native connection collection, one local benchmark run | 1,078.73 ms | 1,024.83 ms |

Navigation measurements use the actual frontend with a synthetic bridge and 850 processes / 1,000 connections. They exclude native IPC and are not native end-to-end latency claims. The first two of twelve alternating switches are discarded. Native collection varies with current sockets and machine load; nettop still needs its second sample. Final initial JavaScript is 213.41 kB, plus the deferred 248.99 kB React chunk.

Second-pass evidence is under ignored `work/app-performance-2/`: `switch-bench.html?mode=before` and `?mode=after` measure actual navigation against the saved baseline; `second-bench.html` measures view markup and DOM layout; `app-regression.html` runs 31 integrated checks. Run each page's test button with the local Vite server. JSON outputs and benchmark logs record before/after results. Added Go benchmarks are `BenchmarkProcessSampleBookkeeping`, `BenchmarkParseConnections`, and macOS `BenchmarkNativeConnectionCollection`; `TestNativeConnectionCancellation` verifies cancellation, and the real localhost transfer test verifies native counters.

All 64 frontend tests, full Go tests, metrics race tests, TypeScript checking and final macOS arm64 packaging passed. Integrated browser checks cover bounded rows, complete-list sorting, bottom rows/details, searching after scrolling, keyboard focus, scroll extent, cached nodes, paused/hidden states, language changes, and metrics updating during a deliberately blocked connection read. Native final-package acceptance covered real process details and scrolling, preloaded connections followed by fresh data, search and bottom scrolling, Settings/Menu manager switching, and close/reopen with PID 23582 unchanged and samples advancing from 21:26:45 to 21:27:22. Tray readout and Windows/Linux remain outside verified acceptance.

## Verification and reproduction

- `bun run test:web`, `bun run typecheck`, `bun run test:go`, `bun run build`.
- `sh scripts/go.sh test -race ./internal/metrics ./internal/trayimage`.
- `sh scripts/go.sh test ./internal/metrics -run 'Test(PublishedMetrics|IncrementalHistory)' -v` reproduces readable snapshots during blocked collection and measures incremental history.
- `sh scripts/go.sh test ./internal/metrics -run '^$' -bench 'Benchmark(MonitorBetweenProcessSamples|NativeCollectors)' -benchmem`.
- `sh scripts/go.sh test ./internal/trayimage -run '^$' -bench BenchmarkRepeatedTrayImage -benchmem`.
- Local browser harnesses and raw logs are retained under ignored `work/app-performance/`. With `bun run dev:web --host 127.0.0.1`, open `/work/app-performance/render-bench.html` and `/work/app-performance/app-regression.html`, then run their check buttons. The first compares saved pre-change views against current views, checks exact DOM parity and 100 deterministic row permutations. The second exercises actual main.ts with a synthetic native bridge: coalesced events, incremental history, cached process lists, focus/scroll, pause/resume, hidden-view catch-up, connection entry/search, rapid navigation lazy React pages, and language changes overlapping a history request.

Native macOS arm64 acceptance covered Overview live data/charts, process selection/details, preloaded Connections followed by fresh collection, connection search, lazy Settings/Menu manager, and close/reopen retaining the same process with advancing samples. Actual system-tray readout remains unverified because system UI inspection timed out; Windows/Linux desktop acceptance was not performed. Final package evidence is recorded in STATUS.md. These changes are local; no commit, push or release is implied.


## Launcher responsiveness — 2026-12-22

An active shortcut now prewarms one hidden Launcher window. Its initial page reads only the appearance and presentation state. It starts searching when shown. Reopening a search selects the text and first row immediately. Enter waits for the current query and ignores a replacement row. On macOS the panel hides before handing a file or folder to NSWorkspace. An error restores the panel only if the user has not summoned it again.

The isolated macOS arm64 probe used a transparent, non-key panel and the built WebKit page. Each of 24 cycles per condition started on row two of nine `lanya` results. Timing ran from dispatching an in-process Carbon event until Go received the page's acknowledgement of DOM focus, selected text and first row. Both versions used a prewarmed window. The median fell from 2.56 to 1.94 ms, and from 34.05 to 2.33 ms with a synthetic 30 ms query delay. This measures selection readiness. It excludes physical keyboard delivery, actual display and completion of the refreshed search. Shortcut dismissal showed no consistent gain.

Across three isolated runs, prewarming cost 103–121 ms of window creation and 15.5–17.0 MiB of main-process physical footprint before first use. This excludes WebKit child processes. Run `bun run verify:browser launcher-panel` for the delayed refresh, keyboard, failure and clipboard scenarios and `sh scripts/go.sh test . -run 'Test(LauncherPrewarmsHiddenWindow|QuitWithHiddenLauncher)' -count=1 -v` for native lifecycle timing.

## Launcher startup memory — 2026-11-03

The November version registered its shortcut and started the file index without creating a hidden WebView. The first invocation created the panel and later invocations reused it. The December responsiveness change above supersedes this startup policy. After each full index build, `debug.FreeOSMemory()` collects scan temporaries and returns unused Go heap pages to the OS. Sampling intervals, file-search scope, index representation and result ranking are unchanged by this optimization.

Local Apple M4 Pro component measurements, using macOS `footprint` physical footprint (MiB), not RSS or a whole-app Activity Monitor comparison:

| Measurement | Before | After |
| --- | ---: | ---: |
| Real home index, 579,832 entries, immediate post-build footprint | 111 MiB | 67 MiB after memory release |
| Independent native Launcher probe, main process before first invocation | 29 MiB with eager hidden panel | 17 MiB with lazy panel |
| Native Launcher windows before first invocation | 1 | 0 |

The direct memory-release call took 6.14 ms, including garbage collection; the index still returned the real file-search results afterward. Its retained Go heap was 41.8 MB (decimal), so this does not eliminate the index's live storage or reduce its scan-time peak. The earlier staged experiment measured 116 → 73 MiB after a separate GC, consistent with the direct probe. Real-home search before the change had a 1.29 ms median and 5.72 ms maximum; indexing/ranking code was not changed.

The native probe loads the built Launcher frontend through MyGo and binds the real Go service. It verified initial DOM focus, a Safari query over real installed apps, close-to-hide, reopening with query preservation and the same window, and application Quit. Two lazy first invocations focused in approximately 0.29–0.65 s; the already-created panel focused in 0.058 s in one comparison. These are local observations, not a latency guarantee. Global-shortcut registration is exercised; invocation is called programmatically in the probe.

Reproduction and local evidence:

- `sh scripts/go.sh test . -run 'Test(LauncherCreatesWindowOnlyOnFirstUse|QuitWithHiddenLauncher)' -count=1`; the added startup regression failed before the lazy-window change and passes afterward.
- `sh scripts/go.sh run work/startup-memory/index_probe.go`; the ignored probe records heap stats and physical footprint before/after direct memory release, retaining the live index through the measurement.
- `sh scripts/go.sh test -overlay work/startup-memory/probe-overlay.json -c -o work/startup-memory/native-probe .`; run once with `ROCKSHINOPS_PROBE_EAGER=1` and once without it. The ignored overlay substitutes only the test entry point; it uses an isolated test preference path and shortcut and does not replace the installed app.
- Raw logs: `work/startup-memory/index-direct-release.log`, `native-eager.log`, `native-lazy.log`, `lazy-before.log`, `lazy-after.log`, `launcher-race.log`, `go-tests.log`, `web-tests.log`, `frontend-build.log`, `package-build.log`.

Go tests, focused launcher race tests, frontend tests, type checking, frontend build and macOS arm64 package build passed. The installed app/preferences were preserved. Whole-app before/after startup footprint, packaged tray text, main-window close/reopen and Windows/Linux desktop behavior remain unverified. The component savings must not be added to claim that a 300 MB application now uses a particular total.


## File-index storage follow-up — 2026-11-03

Each entry now occupies 16 rather than 24 bytes: a folded name is stored directly after its original spelling, with its UTF-8 byte length only when needed. A completed full scan then shares identical name bytes across entries. Paths, parent links, timestamps, spelling/pinyin data and ranking stay per entry; equal filenames in separate directories remain separate results. New filesystem updates still append normally, and the next full rebuild compacts again. The temporary name lookup is discarded after compaction.

Measurements on the same real home and configured scope (approximately 579,870 entries; the live filesystem changed by a few entries between runs):

| Measurement | Previous optimization | Compact entries and shared names |
| --- | ---: | ---: |
| Retained index Go heap, excluding pre-build baseline | 39.8 MB | 29.5 MB |
| Independent index-process physical footprint after returning idle pages | 68 MiB | 57 MiB |
| Immediate post-build process footprint, before returning idle pages | 111 MiB | 118 MiB |
| Full build, one observation | 3.107 s | 3.327 s |
| Search median / maximum across the same 17 queries | 1.312 / 6.255 ms | 1.254 / 6.110 ms |

The heap reduction is approximately 26%. The name-compaction step took 33.8 ms and holds the index lock during that step. Startup/rebuild transient memory was not reduced: the temporary deduplication map requires memory until the existing post-build collection releases it. Timing differences are single local observations; they establish no search speedup. These remain component measurements, not a before/after measurement of the installed desktop app.

Tests cover preserved original names and parent-folder queries when Unicode lowercase encoding is shorter or longer (`İ`, `K`, `Ⱥ`), duplicate filenames, arena growth, pinyin ranking and filesystem additions/removals. Go tests, index race tests, frontend tests, type checking, frontend build and macOS arm64 packaging passed. Local evidence is in ignored `work/index-memory/`: `home-before.log`, `home-packed.log`, `footprint-before.log`, `footprint-packed.log`, `index-race.log`, `go-tests.log`, `web-tests.log`, `package-build.log`. The existing real-home and memory probes above reproduce the final measurement; `timing-overlay.json` adds timing output without modifying production code.

A native WKWebView probe bound the real Launcher service and built the live home index (579,905 entries): Safari app search, the real 第一题复核成绩.xlsx file result, first-load focus and panel close/reopen with query retention passed (`work/index-memory/native-file-search.log`). The installed app/preferences were preserved; packaged tray text, main-window lifecycle and Windows/Linux desktop acceptance remain open.


## Runtime memory and rolling history — 2026-11-03

History eviction now reuses the existing slice storage instead of allocating and copying the whole retained hour on every sample. Public History/HistorySince reads still return copies. A regression covers repeated eviction, the inclusive retention boundary, previously returned snapshots and long gaps. A full-history benchmark with 850 synthetic processes measured 298,643–298,661 B per sampling tick before and 118,417–118,418 B afterward (three 1,000-tick runs each), approximately 60% less allocation. This is reduced allocation churn after the history window fills, not a 60% reduction in resident application memory. Timing was affected by concurrent machine activity; no CPU-speedup claim is made.

The Settings/Menu Bar/Launcher/Cleanup React bundle is now loaded on first navigation. Process and connection data still preload as before, preserving cached table entry. An isolated native instance uses the real main window, samplers and configured home index, with its own preference directory and shortcut; login-item initialization and updater polling are omitted. It starts on Overview, samples memory 20 seconds after the main window is created, then enters Settings and checks main-window close/reopen. It preserves the installed app and user preferences.

| Native probe observation | Startup React preload | Forms loaded on demand |
| --- | ---: | ---: |
| Main page WebKit physical footprint before visiting forms | 74–75 MiB | 70–71 MiB |
| First Settings render, click through next animation frame | 29 ms | 52 ms |
| Go heap after collection, approximately 580k indexed entries | 33.68 MB | 33.68–33.69 MB |

The WebKit saving lasts until a form page loads the bundle. The main process varied around 89–92 MiB; its footprint plus the main WebContent process was approximately 165–166 MiB before and 159–162 MiB afterward. These totals exclude GPU/network processes and do not represent the user's installed instance with its existing settings. Disabling all inspection preloads saved more WebKit memory in a separate probe, but was not adopted because first connection entry would need to wait for collection. No sampling interval, history duration or file-search scope changed.

Evidence and reproduction:

- `sh scripts/go.sh test ./internal/metrics -run '^Test(RollingHistory|IncrementalHistory)' -bench '^BenchmarkMonitorFullHistory$' -benchtime=1000x -count=3 -benchmem`.
- Ignored `work/runtime-memory/history-before.log` and `history-after.log` hold the three-run allocation comparison; `metrics-race.log` and `go-tests.log` record passing race/full Go tests.
- `baseline.log`, `preload-repeat.log`, `no-react-preload.log` and `final.log` record native memory and interaction checks. `overlay.json` and `profile_test.go.txt` define the isolated test entry point; the WebKit PID is read through a private selector only in this diagnostic harness, never production code. `no-preload.log` is the unshipped broader experiment.
- `web-tests.log` and `package-build.log`: frontend tests, TypeScript check, frontend build and macOS arm64 app/DMG packaging passed. The final production frontend is used by the `final` native probe.

Native probe first Settings rendering and main-window close/reopen passed. Installed-app replacement, packaged tray text and Windows/Linux desktop behavior remain unverified. No installation, commit, push or release was performed.


## Name-compaction allocation follow-up — 2026-11-03

The lookup now converts the name bytes directly in the map lookup, so Go can avoid allocating a string for an already-seen name. Only new names acquire an owned string before in-place packing changes the backing bytes. The algorithm, stored index and search results are unchanged.

`BenchmarkNameCompaction` uses 200,000 entries with 80,000 distinct names, including uppercase names with folded storage. Three runs of ten iterations, excluding fixture cloning:

| Per compaction | Before | After |
| --- | ---: | ---: |
| Allocated bytes | 11,655,864–11,655,876 | 9,735,865–9,736,928 |
| Allocations | 200,531 | 80,531–80,532 |
| Elapsed time | 6.20–6.23 ms | 5.31–5.49 ms |

This reduces allocation bytes by approximately 16% and allocation count by approximately 60% in this fixture. It does not reduce the retained index size. Reproduce with `sh scripts/go.sh test ./internal/fileindex -run '^$' -bench '^BenchmarkNameCompaction$' -benchtime=10x -count=3`.

A sorting alternative was rejected: its fixture allocations were lower but compaction was about three times slower, and three real-home process runs had overlapping footprint peaks (116–128 MiB for the original hash lookup, 111–125 MiB for sorting). Phase probes of the adopted lookup still varied: the pre-compaction scan already reached 97–113 MiB peak, and the full build reached 108–120 MiB. These are separate local observations with garbage-collection timing and a live filesystem, not evidence of a peak-memory improvement. No GC tuning or sampling/search-scope change was adopted.

Evidence: ignored `work/index-peaks/compaction-before.log`, `compaction-final.log`, `real-{before,sorted}-{1,2,3}.log` and `phase-{before,lookup}.log`. Go and frontend tests, index race tests, TypeScript check, frontend build and macOS arm64 packaging passed (`go-tests.log`, `web-tests.log`, `index-race.log`, `package-build.log`).

The first native Launcher probe timed out waiting for the Safari result after input focus (`native-file-search.log`). An instrumented rerun confirmed backend results, rendered Safari and the real 第一题复核成绩.xlsx result from 580,052 indexed entries, and passed panel close/reopen reuse (`native-diagnostic.log`). The timeout did not reproduce and its cause remains undetermined; this is a passing rerun, not evidence that the intermittent failure is resolved. Packaged tray text, installed-app lifecycle and Windows/Linux desktop acceptance remain open. The installed application and user preferences were preserved; no commit, push or release was performed.


## Scan path allocation — 2026-11-03

Full scans now construct the relative child path only for directories, where it is used by skip rules and the traversal queue. Files already store their parent index and filename; their temporary relative path was unused. Traversal scope, ordering, timestamps, search scoring and watch updates are unchanged.

Three alternating independent-process runs on the configured real home, approximately 580,064–580,069 entries:

| Full scan measurement | Before | After |
| --- | ---: | ---: |
| Cumulative allocated bytes | 784.8–786.5 MB | 729.0–729.5 MB |
| Allocation count | 5,057,224–5,057,390 | 4,569,857–4,570,234 |
| Elapsed time | 3.31–3.48 s | 3.42–3.56 s |
| Peak process footprint | 116–123 MiB | 110–122 MiB |
| Post-collection process Go heap, including baseline | 31.6 MB | 31.6 MB |

Each scan avoided approximately 56 MB of cumulative allocation (~7%) and 487,000 allocations (~10%). This is less allocation churn, not a 56 MB decrease in simultaneous or resident memory. Peak ranges overlap and elapsed time did not improve in these runs; neither a peak reduction nor a speedup is claimed.

A repeatable fixture of 100 folders with 50 files each measured 4.057–4.073 MB/op before and 3.898–3.910 MB/op afterward, with approximately 5,000 fewer allocations per build. Reproduce with `sh scripts/go.sh test ./internal/fileindex -run '^$' -bench '^BenchmarkBuild$' -benchtime=10x -count=3`. Fixture setup is excluded from measurement.

Local evidence: ignored `work/index-scan/build-{before,after}.log` and `real-{before,after}-{1,2,3}.log`; `probe-overlay.json` adds cumulative-allocation measurements to the existing real-home probe. Index race tests, full Go tests and frontend tests passed (`index-race.log`, `go-tests.log`, `web-tests.log`).

Type checking, frontend build and macOS arm64 app/DMG packaging passed (`package-build.log`). The native Launcher probe passed first focus, Safari search, real 第一题复核成绩.xlsx search from 580,094 indexed entries, and panel close/reopen reuse (`native.log`). Packaged tray text, installed main-window lifecycle and Windows/Linux desktop acceptance remain unverified. No installation, commit, push or release occurred.


## Temporary scan records — 2026-11-03

Temporary directory entries now carry the same unsigned Unix seconds already used by the retained index, converting once at the filesystem boundary. On arm64, the record shrinks from 48 to 24 bytes. Timestamp precision, pre-epoch clamping, ranking and directory-change detection remain unchanged. The existing directory-reading API is retained.

Three alternating real-home runs (approximately 580,121–580,126 entries) measured cumulative allocation of 728.84–729.04 MB before and 714.45–714.89 MB afterward: approximately 14.4 MB (~2%) less temporary allocation per full scan. Build times were 3.48–3.60 s before and 3.41–3.49 s afterward; these local runs do not establish a speedup. Collected process Go heap remained 31.6 MB including baseline. Peak physical footprint was 105–128 MiB before and 105–120 MiB afterward; overlapping ranges do not establish a peak-memory improvement.

Two directory-reading alternatives were not adopted. Reading FileInfo directly lowered fixture allocations but changes handling of individual stat failures. Reading names then performing Lstat preserved skip handling and lowered real-home allocation to approximately 682 MB, but took 3.79–3.83 s versus 3.42–3.52 s for the baseline, without lowering retained memory. Those experiments remain outside production code.

Evidence is in ignored `work/index-list/final-{before,compact}-{1,2,3}.log`; the existing real-home probe is instrumented through `probe-before-overlay.json` to report cumulative allocations. Full Go/frontend tests and index race tests passed (`go-tests.log`, `web-tests.log`, `race.log`), including timestamp precision, ranking, Unicode/pinyin and filesystem refresh regressions.

Type checking, frontend build and macOS arm64 packaging passed (`work/index-list/package-build.log`). The native Launcher probe passed initial input focus, Safari search, the real 第一题复核成绩.xlsx result from 580,151 entries, and panel close/reopen reuse (`native.log`). Installed-app replacement, packaged tray text/main-window lifecycle and Windows/Linux desktop acceptance remain open. No commit, push or release occurred.


## Idle wakeups, startup, FileIndex heap, and frontend bundle pass — 2026-12-04

Sampling intervals, 1-hour trend history retention, metric definitions, and file-search scope/ranking are unchanged.

- **Background sampling & IPC**: `Monitor.SetActive(false)` skips process enumeration, power-assertion reads, and detailed HID/electrical/fan sensor reads while the main window is hidden or not yet created, keeping all 1-hour `Trend` history metrics (including SMC temperature summaries) and tray readings current. `MetricsChanged.Broadcast` is skipped when the main window is hidden, and tray label/tooltip updates deduplicate unchanged strings and remove the redundant tooltip write.
- **Sensors (macOS)**: Missing AppleSMC keys are negative-cached; present keys are read in a single `lo_smc_read_batch` CGO call; `hid_open` pre-filters `PMU tdie*` services once so `lo_hid_hottest_die` avoids copying `Product` properties and polling unrelated HID services; `CollectSensorsSummary` reads only `cpu`/`gpu`/`ssd`/`battery` temperature channels for background trend history.
- **Idle wakeups**: Keep Awake runs its 1-second countdown ticker only while a timed session is active (0 goroutines/timers when idle or indefinite). Clipboard recording peeks `NSPasteboard.changeCount` and `accessBehavior` before reading `.cleared` from disk, eliminating idle 350 ms file reads.
- **Cold startup & main WebView lifecycle**: `metrics.ReadMachine` (including `system_profiler`, ~244 ms on this Mac) runs asynchronously at startup and synchronizes in `System.Initialize`. Login-item launches defer creating the main `WKWebView` until first open, and a hidden main window is destroyed after 5 minutes idle and recreated on demand while keeping pending Settings / Menu Bar / Calculator opens intact.
- **Pointer-free FileIndex storage**: Replaced `children map[int32][]int32` and `spelled map[int32][]syllable` with pointer-free `firstChild map[int32]int32`, `nextSibling []int32`, and an encoded `spelledData []byte` + `spelledAt map[int32]spelledSpan` arena, trimming excess slice capacity after `Build`.
- **Frontend rendering & localization bundles**: 2-second metric snapshots update only the sidebar metrics on non-metric pages instead of triggering React re-renders (`Calculator`, `Settings`, `Launcher`, `Cleanup`, `MenuBar`). Vite strips identity entries (`key === value`) from `zh.json` (74 KB → 836 B) and extracts only the ~25 strings used by `launcher.ts` / `clipboard-ui.ts` from the shared catalogs.
- **Clipboard caches**: Added bounded in-memory caches for SHA-256 text previews/lowercased search text and rendered image thumbnails/previews, evicted immediately on retention removal or Clear History while keeping `Cache-Control: no-store`.

Local Apple M4 Pro measurements:

| Measurement | Before | After |
| --- | ---: | ---: |
| `BenchmarkCollectSensors` (active full) | 99.02 ms / 21,544 B / 281 allocs | 35.92 ms / 19,552 B / 98 allocs |
| `BenchmarkCollectSensorsSummary` (hidden background) | 99.02 ms / 21,544 B / 281 allocs | 2.61 ms / 4,723 B / 16 allocs |
| `TestHome` real home (~1,431,832 entries) retained Go heap | 72.2 MB | 48.8 MB |
| `TestHome` real home full build (one run each) | 8.788 s | 8.039 s |
| Shared `clipboard-ui` JS chunk | 146 KB | 6.4 KB |
| Launcher total JS (`launcher` + shared chunks) | 166.6 KB | 29.0 KB |
| Main window initial JS (`main` + shared chunks) | 312.6 KB | 246.0 KB |
| `BenchmarkClipboardTextSearch` (100 cached `.txt` entries) | — | 0.338 ms / 116 KB |

Verification: `sh scripts/go.sh test ./...`, `sh scripts/go.sh test -race . ./internal/metrics ./internal/fileindex`, `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` and `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` builds, `bun run test:web` (110 pass), `bun run typecheck`, `bun run build:web`, and `bun run build` (macOS arm64 `.app` + `.dmg`) all passed. Live desktop tray readout, main-window close/reopen/idle-reclaim interaction, and Windows/Linux interactive desktop acceptance remain unverified.


## Deep native collectors, bulk traversal, FileIndex compression, and frontend splitting — 2026-12-04

Sampling intervals, metric definitions, file-search scope and ranking remain unchanged.

- **macOS native hardware & process collectors**: Cached the `IOAccelerator` service handle and model name, reading only `PerformanceStatistics` via `IORegistryEntryCreateCFProperty` instead of copying the full driver dictionary (with automatic re-enumeration on error). Cached `hw.memsize`, `mach_timebase_info`, and the `AppleSmartBattery` handle. Shrunk the C process transfer struct from `lo_process` (4,408 B, ~8.8 MB `calloc` per tick) to `lo_process_stat` (80 B), hoisted `os.Getuid()`, and added a double-buffered `(pid, start, comm)` identity cache so steady-state processes skip `proc_name`, `proc_pidpath`, and Go string allocations.
- **macOS sensors**: Precompiled `fullSMCPlan` (eliminating per-tick key slices, maps, and `fmt.Sprintf` fan source formatting) and ran AppleSMC batch reads concurrently with `lo_hid_hottest_die`.
- **FileIndex (`getattrlistbulk`, ASCII zero-copy folding, `dirSpans`, search pruning)**:
  - Replaced `os.ReadDir` + per-file `d.Info()` (`lstat`) on macOS with batched `getattrlistbulk` (falling back to the portable path on `ENOTSUP`/`ENOSYS`/`EINVAL`) and single-buffer filename packing.
  - Replaced `firstChild map[int32]int32` + `nextSibling []int32` with sorted contiguous `[]dirSpan` + sparse `extraChildren` for incremental updates.
  - Stored folded lowercase bytes only for names with non-ASCII case changes; ASCII-only uppercase names set `flagUpper` and fold inline, while lowercase names retain the SIMD `bytes.IndexByte`/`bytes.HasPrefix` path.
  - Added mathematically lossless score-bound pruning (`minRaw`) and prefix fast-path filtering in `Search`, plus full `flagSharedName` marking for the first occurrence of shared names and precomputed `skipPathPrefixes`.
- **Space scan, connections, devices, and icons**: Added macOS `getattrlistbulk` traversal to `ScanSpaceTree` with C-side aggregation for regular single-link files below `spaceDetailBytes`; eliminated per-field string allocations in `parseConnections` via byte-level PID parsing and common protocol/family/state interning; paused `devices.Monitor` 5-second background polling while the main window is hidden (refreshing on return); cached `/computer` PNGs in `appicon`.
- **Frontend lazy localization & React page splitting**: Split `en.json` (72.88 kB) into a dynamic chunk loaded on demand via `ensureLanguage` so Chinese-locale startups skip parsing it, and converted the five React views in `react-pages.tsx` to `React.lazy` chunks.

Local Apple M4 Pro measurements (compared against the post-P0–P2 baseline above):

| Measurement | Before | After |
| --- | ---: | ---: |
| `BenchmarkNativeCollectors/hardware` | 1.88 ms | 0.59 ms |
| `BenchmarkNativeCollectors/processes` | 3.18 ms / 151.9 KB / 1,013 allocs | 0.97 ms / 102.7 KB / 5 allocs |
| `BenchmarkCollectSensors` (active full) | 38.3 ms / 19.6 KB / 98 allocs | 34.3 ms / 7.4 KB / 42 allocs |
| `BenchmarkParseConnections` (1,500 rows) | 295.8 µs / 945.7 KB / 12,013 allocs | 197.3 µs / 338.5 KB / 4,501 allocs |
| `BenchmarkScanSpaceTree` (5,000 files) | — | 1.05 ms / 65.6 KB / 926 allocs |
| `BenchmarkBuild` (5,000 files) | 6.72 ms / 3.79 MB / 27,327 allocs | 1.37 ms / 0.97 MB / 796 allocs |
| `BenchmarkNameCompaction` (200k entries) | 5.38 ms / 9.74 MB | 3.65 ms / 6.06 MB |
| `TestHome` (~1.43M entries) retained Go heap | 48.9 MB | 38.1 MB |
| `TestHome` (~1.43M entries) full build | 7.84 s | 6.46 s (5.78–6.46 s) |
| `TestHome` search p50 / max (17 queries) | 3.10 ms / 17.24 ms | 2.86 ms / 4.70 ms |
| Main window initial JS (zh locale) | 251.5 kB | 178.4 kB (`en` 72.9 kB lazy) |
| Shared `react-pages` JS chunk | 330.1 kB | 213.8 kB (+ 5 lazy page chunks: 4.5–40.7 kB) |

Verification: `sh scripts/go.sh test ./...`, `sh scripts/go.sh test -race . ./internal/metrics ./internal/fileindex ./internal/devices ./internal/appicon ./internal/trayimage`, `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` and `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` builds, `bun run typecheck`, `bun run test:web` (110 pass), `bun run build:web`, and `bun run build` (macOS arm64 `.app` + `.dmg`) all passed. Live desktop tray readout, close/reopen/idle-reclaim lifecycle, and Windows/Linux interactive desktop acceptance remain unverified.


## Production-grade native, bulk-I/O, ring-buffer, and frontend pass — 2026-12-17

Sampling intervals, metric definitions, file-search scope/ranking, and uninstall safety checks are unchanged.

- **macOS native collectors & Monitor (`internal/metrics`)**:
  - Batched macOS CPU/memory/GPU/disk/network/battery/uptime reads into a single `lo_read_hardware` CGO call with cached sysctl MIBs, cached `IOBlockStorageDriver` services (periodic re-enumeration for hot-plug), reusable network/PID scratch buffers, and interned interface/disk names.
  - Replaced `Monitor` history slice copying with an O(1) circular ring buffer (`historyBuf`/`historyHead`/`historyLen`) with binary-searched `HistorySince`, reused `GroupApps` scratch maps, and packed `Trend` float pointers into a single `[8]float64` backing array.
  - Indexed steady-state process metadata by PID with `(start, comm)` validation and reused `lo_process_stat` buffers via `lo_read_processes_into`.
- **Connection metrics (`internal/metrics/connection_metrics.go`)**:
  - Added fast ASCII counter/PID parsers, unquoted CSV splitting (retaining `encoding/csv` fallback for quoted lines), stack-buffered `netip.Addr.AppendTo` endpoint normalization, and a single backing slice for attached metrics.
- **FileIndex (`internal/fileindex`)**:
  - Pooled macOS `getattrlistbulk` C contexts (`lo_list_ctx`) with inline output for common directories and single-buffer Go filename decoding; tightened `compactNames` hash table probing and `Search` length/score-bound pruning.
- **Uninstall, space scan & clipboard (`uninstall_darwin.go`, `space_darwin.go`, `clipboard_history.go`)**:
  - Replaced macOS `InstalledApps` and `scanAppRoots` directory traversal with pooled `getattrlistbulk` packed listings (retaining `WalkDir` fallback on unsupported filesystems) and explicit stack traversal.
  - Pooled `lo_space_ctx` buffers for `ScanSpaceTree` C-side small-file aggregation.
  - Switched clipboard text cache to `sync.RWMutex` and reused stack path buffers in `loadClipboardTextInDir` during search.
- **Frontend hot paths (`src/`)**:
  - Switched `trendStats` to binary-searched `historyRange`; cached `Intl.DateTimeFormat` in `timeLabel` and hoisted `escapeHTML` lookup maps; reused `<template>` and typed-array LIS bookkeeping in `live-content.ts`.
  - Coalesced `chart-inspection.ts` `pointermove` via `requestAnimationFrame`, cached plot `DOMRect` during hover, reused tooltip DOM nodes, and skipped writes for unchanged snapped samples.
  - Replaced per-tick `JSON.stringify` prop diffing in `react-pages.tsx` with shallow/leaf field comparison and guarded unchanged `.activity-scroll` restoration writes in `main.ts`.
- **Menu hover & tracking responsiveness**:
  - Disabled Core Animation's 0.25 s implicit `CATransition` on `KeepOpen` backdrop sublayers, suppressed background tray/clipboard/Keep Awake `RunOnMain` wakeups while menus are tracking (flushing on close), and restricted local/global motion monitors to hover/panel-open states.

Local Apple M4 Pro measurements (3-run medians vs. pre-pass v0.4.5 baseline on the same host):

| Measurement | Before | After |
| --- | ---: | ---: |
| `BenchmarkNativeCollectors/hardware` | 136 µs / 5,928 B / 64 allocs | 111 µs / 1,601 B / 4 allocs |
| `BenchmarkNativeCollectors/processes` | 717 µs / 102.7 KB / 5 allocs | 647 µs / 102.7 KB / 4 allocs |
| `BenchmarkMonitorFullHistory` | 25.7 µs / 57.0 KB / 5 allocs | 18.7 µs / 49.8 KB / 3 allocs |
| `BenchmarkProcessSampleBookkeeping` | 37.5 µs / 147.5 KB / 1 alloc | 35.1 µs / 147.5 KB / 1 alloc |
| `BenchmarkParseAndAttachConnectionMetrics` | 433 µs / 661 KB / 2,252 allocs | 327 µs / 656 KB / 638 allocs |
| `BenchmarkBuild` (`fileindex`, 5k files) | 1.36 ms / 990 KB / 645 allocs | 1.23 ms / 849 KB / 423 allocs |
| `BenchmarkNameCompaction` (200k entries) | 2.96 ms / 3.38 MB / 2 allocs | 1.75 ms / 3.38 MB / 2 allocs |
| `BenchmarkScanSpaceTree` (5k files) | 1.08 ms / 64.7 KB / 923 allocs | 1.08 ms / 42.7 KB / 520 allocs |
| `BenchmarkInstalledApps` | 318 µs / 87.7 KB / 853 allocs | 265 µs / 12.4 KB / 118 allocs |
| `BenchmarkSearchAppRoots/serial` | 1.87 ms / 1,041 KB / 7,245 allocs | 1.33 ms / 50.1 KB / 461 allocs |
| `BenchmarkSearchAppRoots/parallel` | 2.67 ms / 1,039 KB / 7,195 allocs | 2.26 ms / 48.5 KB / 410 allocs |
| `BenchmarkClipboardTextSearch` | 26.1 µs / 17.5 KB / 112 allocs | 11.2 µs / 1.46 KB / 12 allocs |

Verification: `sh scripts/go.sh test ./...`, focused `-race` (`./internal/metrics`, `./internal/fileindex`, `./internal/menubar`, root `Test(Clipboard|InstalledApps|SearchAppRoots|MenuTracking|KeepAwake)`), `sh scripts/go.sh vet ./...`, `GOOS=windows GOARCH=amd64` and `GOOS=linux GOARCH=amd64` builds, `bun run typecheck`, `bun run test:web` (181 pass), `bun run build:web`, and `bun run build` (macOS arm64 `.app` + `.dmg`) passed. Installing over `/Applications/RockshinOps.app`, live menu-hover/tray/close-reopen desktop checks, and Windows/Linux interactive acceptance remain open.

## Post-refactor performance pass — 2026-12-27

All sampling intervals, metric definitions, IPC contracts, process-identity checks, charge-limit safety rules and platform boundaries are unchanged.

- **File index search (`internal/fileindex`)**:
  - Added reverse bounded subsequence fast paths (`inOrderLowerNoSpace` / `inOrderFoldNoSpace`) for spaceless queries while preserving exact score tiers, `minRaw` early exit and space-skipping semantics (`TestInOrderFastPathEquivalence`).
  - Added a pooled 512-slot per-search score cache, direct `scoreLower` path for ordinary lowercase ASCII names, raised parallel sharding threshold to `n/32768`, and executed shard 0 on the caller goroutine to avoid unnecessary mutex/condvar overhead on medium indexes.
- **Tray image cache & lazy companion rendering (`internal/trayimage`, `internal/tray`, `desktop_tray.go`)**:
  - Expanded `imageCache` from 1 slot to a bounded 8-slot LRU so alternating main tray, companion battery tray and Settings preview renders stop evicting one another (`TestImageCacheRetainsMultipleAlternatingItems`).
  - Added lazy `BatteryPlan.RenderImage` so `Presenter.paintBattery` generates companion battery PNGs only when the key changes and `Ensure`/`Update` actually runs (`TestPresenterBatteryRenderImageIsLazy`).
- **Connection telemetry parsing & attachment (`internal/metrics/connection_metrics.go`)**:
  - Pooled `nettop` read buffers, frame-0 maps, duplicate maps and scratch string arenas; eliminated the intermediate frame-1 map by computing rates directly into chunked backing storage and an immutable result string arena during frame 2.
  - Pooled `attachConnectionMetrics` duplicate-detection scratch maps and arenas so each socket probes `samples` once (`TestConnectionMetricsPoolIsolationAndMultiFrame`).
- **macOS native collectors, battery flyout & menu bar PNG encoding (`internal/metrics`, `internal/menubar`, `battery_tray.go`, `main.go`)**:
  - Read `AdapterDetails.Watts` directly from the cached `AppleSmartBattery` IORegistry entry (~12 µs) and kept `IOPSCopyExternalPowerAdapterDetails()` XPC (~89 µs) strictly as fallback when `Watts` is unavailable.
  - Cached HID sensor `"Product"` names once in `hid_open()` and interned them on the Go side via `internCString`.
  - Stopped the battery flyout from toggling `monitor.SetActive(true)` or forcing `refresh(true)` (avoiding full 850-process, disk-volume, power-assertion and SMC sensor sweeps just to inspect battery state).
  - Added a single-`NSBitmapImageRep` fast path in `MBPNG` (skipping the TIFF round-trip) and a bounded weak-key `NSMapTable` cache for unchanged own-item images in `agent_darwin.m`.
- **Frontend table & chart hot paths (`src/views.ts`, `src/charts.ts`, `src/main.ts`)**:
  - Decoupled `orderedProcesses` and `cachedConnectionRows` memoization from `tableWindow` and `selectedProcess` so virtualized scrolling and row selection no longer re-filter/re-sort 850 processes or 500 connections, reused a module-level `Intl.Collator`, and shared `cachedConnectionRows` with `connectionSubtitle`.
  - Eliminated duplicate `trendStats` passes on CPU/GPU views and redundant `updatedAt` parsing across Overview cards; avoided per-bucket JS array allocations in `dots()` and skipped the first scan pass in `lineChart()` when `max > 0` on large histories; hoisted `cutoff` and reused `trendTime` in `recordProcessSample`.

Local Apple M4 Pro component measurements (same-host before/after):

| Measurement | Before | After |
| --- | ---: | ---: |
| `BenchmarkSearch` (`fileindex`, 200k entries) | 1.24–1.43 ms / ~8 KB / 63 allocs | 259–268 µs / 3.1 KB / 38 allocs |
| `BenchmarkRepeatedTrayImage` | 20.98 ns / 0 B / 0 allocs | 12.3–14.4 ns / 0 B / 0 allocs |
| `BenchmarkAlternatingTrayImages` (3 alternating items) | 1.95 ms / 7,249 B / 16 allocs | 25.1–25.4 ns / 0 B / 0 allocs |
| `BenchmarkParseAndAttachConnectionMetrics` (500 sockets) | 679 µs / 656 KB / 638 allocs | 306–357 µs / 172 KB / 12 allocs |
| `BenchmarkNativeCollectors/hardware` | 1.72 ms / 1.8 KB / 5 allocs | 1.04–1.06 ms / 1.8 KB / 5 allocs |
| Frontend `connections-query-scroll` (500 rows, Bun fixture) | 0.676 ms/op | 0.080 ms/op |
| Frontend `processes-scroll` (850 rows, Bun fixture) | 0.171 ms/op | 0.069 ms/op |
| Frontend `processes-select` (850 rows, Bun fixture) | 0.201 ms/op | 0.093 ms/op |
| Frontend `cpu` / `gpu` / `overview` / `dots` (1,800 points) | 0.413 / 0.258 / 0.613 / 0.067 ms | 0.290 / 0.209 / 0.506 / 0.040 ms |

Verification: `bun run verify` (`bun run test:web` 233 pass / 5,588 assertions, `tsc --noEmit`, `sh scripts/go.sh test ./internal/...`, `bun run test:go:race`, root Go tests, `scripts/verify/native.sh` in `.logs/native-OuDxLy/verification.log`, and `scripts/verify/browser.mjs` 42/42 bilingual scenarios in `.logs/browser-DTcSl5`), `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` and `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` builds, `bun run build:web`, and `bun run build` (`build/darwin-arm64/RockshinOps.app` + `.dmg`) all passed. Live physical tray text, physical close/reopen, real charge-helper / lid authorization, multi-display drag, and Windows/Linux interactive desktop acceptance remain open.

## Two optimization rounds after the three review passes — 2026-12-27

The baseline includes the fixes on the local refactor. Measurements used the same Apple M4 Pro, macOS 27.3, Go 1.27.3 and frontend lockfile. The package comparison uses the same arm64 build command at each stage.

### Native work

The first pass reuses socket lookup tables only after the output rows own their counters. Both frames count toward the pool threshold, including discarded duplicate tuples. A 24,000-socket frame followed by an empty frame left 9,178,560 bytes of extra heap after one forced collection before the retention fix, versus 640 bytes after it (three-run medians, single Go CPU). This measures temporary pool retention. The test holds the input and results for one call and uses no live sockets.

Tray projection formats each reading once and compares the actual battery appearance and label. The second pass reduced Process from 168 to 160 bytes on arm64 and avoids copies while ranking CPU usage. The array order and JSON values matched across 128 snapshots and 10,186 generated process records.

| Go benchmark | After fixes | After both rounds |
| --- | ---: | ---: |
| Parse 1,500 sockets | 143,670.5 ns / 409,605.5 B | 142,321 ns / 409,606 B |
| Match and attach counters for 500 sockets | 298,973 ns / 171,871 B | 285,846.5 ns / 64,189 B |
| Refresh between process samples | 168.9 ns / 136 B | 169.1 ns / 136 B |
| Refresh with full history | 21,067.5 ns / 49,757 B | 18,410.5 ns / 47,026 B |
| Update process bookkeeping | 39,945 ns / 147,469 B | 37,557.5 ns / 139,276 B |
| Prepare battery status item | 716.1 ns / 1,641 B | 203.5 ns / 272 B |
| Prepare main status item | 1,804 ns / 1,337 B | 1,152 ns / 936 B |

Each Go column is a median of six interleaved 400 ms runs per build. The table reports time and bytes allocated per operation. The connection benchmark processes two fixed frames with 500 sockets. The monitor uses 850 generated processes, 100 apps and a 1,800-point history. Tray numbers cover projection with a warm image cache. Host load can move the timings more than a few percent.

```sh
sh scripts/go.sh test -run '^$' -bench '^Benchmark(ParseAndAttachConnectionMetrics|MonitorBetweenProcessSamples|MonitorFullHistory|ProcessSampleBookkeeping|ParseConnections)$' -benchmem -benchtime=400ms -count=6 ./internal/metrics
sh scripts/go.sh test -run '^$' -bench '^BenchmarkTrayProjection$' -benchmem -benchtime=400ms -count=6 .
```

The second size pass kept stable Launcher ordering and reused lowercase name keys. Five-run medians for broad queries over 300 and 1,200 apps fell by 35.3–47.4%. Searching 1,200 apps for `a` went from 1.124 to 0.592 ms. Unmatched queries moved by less than 1%. A three-app file mix used 73 allocations instead of 71, while bytes fell from 12,019 to 8,957. Clipboard and disk sorting experiments slowed their target paths and were discarded.

### Frontend work

The first pass skips equal live DOM subtrees. The second computes one time bucket per point across the six Overview charts with separate valid counts for each series. All 8,190 comparisons of generated chart output matched byte for byte. The second pass alone reduced one-hour Overview time by 33–35% and left the default 60-second window flat. Both passes together produced the following results.

| Headless Chrome 159, ms per render and DOM patch | English before → after | Chinese before → after |
| --- | ---: | ---: |
| Overview, 1 hour | 0.7542 → 0.3625 | 0.7417 → 0.3542 |
| Overview, 60 seconds | 0.5125 → 0.2667 | 0.5000 → 0.2667 |
| Scroll 850 processes | 1.1583 → 0.4750 | 1.1625 → 0.4708 |
| Scroll 500 connections | 1.5667 → 0.6333 | 1.4042 → 0.5500 |
| Refresh 500 connections | 1.5708 → 0.9667 | 1.4375 → 0.8917 |

Each sample averages 24 calls to `renderBody` plus `updateLiveContent`. Each median uses 15 samples across three alternating runs with 1,800 time points. Every batch was checked against a full rebuild and compared with the other version. This excludes IPC, layout, paint and native collection. A separate hidden WebKit check exercised the production bundle, Go bindings, two queued calculations, live CPU updates, locale switching and close/reopen.

The same fixed inputs and timing loop ran in a transparent, nonactivating MyGo WKWebView. Both implementations ran in the same window in alternating order. All 16 language and scenario pairs matched the full DOM output.

| macOS WebKit, ms per render and DOM patch | English before → after | Chinese before → after |
| --- | ---: | ---: |
| Overview, 1 hour | 0.9583 → 0.4167 | 0.9167 → 0.4167 |
| Overview, 60 seconds | 0.7500 → 0.3333 | 0.7500 → 0.3333 |
| Scroll 850 processes | 1.5000 → 0.5000 | 1.5000 → 0.5000 |
| Scroll 500 connections | 1.7500 → 0.6667 | 1.8750 → 0.6667 |
| Refresh 500 connections | 1.8333 → 0.9583 | 2.1250 → 0.9167 |

### Packaged size

| Artifact | After fixes → first round → second round, bytes | Total change |
| --- | ---: | ---: |
| App bundle | 19,479,051 → 15,483,499 → 15,450,651 | -20.68% |
| arm64 executable | 19,069,376 → 15,073,824 → 15,040,976 | -21.12% |
| DMG | 6,398,464 → 5,134,848 → 5,128,704 | -19.84% |
| Frontend dist | 975,388 → 964,588 → 956,732 | -1.91% |
| Frontend gzip | 335,878 → 335,261 → 335,169 | -0.21% |
| CSS | 191,032 → 180,201 → 172,103 | -9.91% |
| JavaScript | 714,079 → 714,110 → 714,352 | +0.04% |

The first size pass used AppKit for macOS update progress and kept MyGo UI on Windows and Linux. On identical frontend assets that change saved 3,979,152 bytes in the executable. The second pass reduced native sorting code and replaced repeated numeric and shadow expansions with small shared CSS utilities. CSS saved 10,831 and 8,098 bytes respectively. The two frontend performance passes added 273 bytes of JS in total. The first and second CSS comparisons matched 44 and 54 pairs of screenshots respectively. The second also checked hover and interaction states.

Run `bun run build:web` and `sh scripts/mygo.sh build -platform darwin/arm64` from each snapshot. The app and dist totals sum regular file sizes in bytes. The gzip total sums individual files compressed at level 9 with a zero timestamp. DMG compression and build metadata can vary across builds. The package has a local ad hoc signature. Physical desktop interaction and release signing remain separate.
