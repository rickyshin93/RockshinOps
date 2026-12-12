# RockshinOps

[![Build and release](https://github.com/rickyshin93/RockshinOps/actions/workflows/build.yml/badge.svg)](https://github.com/rickyshin93/RockshinOps/actions/workflows/build.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**RockshinOps is a free, open-source desktop system monitor for macOS, Windows and Linux**, built with Go, MyGo and TypeScript. Monitor CPU, memory, disk, network, processes and connections. Keep useful metrics in the menu bar, inspect live activity, and see what takes up disk space.

[Website](https://rickyshin93.github.io/RockshinOps/) · [简体中文](README.zh-CN.md) · [Download](https://github.com/rickyshin93/RockshinOps/releases) · [Project status](STATUS.md)

Live pages reuse DOM nodes, large process/connection tables render visible rows, history updates transfer only new samples, and slow inspection reads stay independent of live metrics. Native collection remains independent of rendering. See [performance design and measurements](docs/performance.md).

## Platform status

| Package | Architecture | Monitoring status |
| --- | --- | --- |
| macOS | Apple Silicon / arm64 | Native collectors; interactive desktop acceptance on Apple Silicon |
| macOS | Intel / x86_64 | Same macOS collectors; CI build and automated tests |
| Windows | x86_64 / amd64 | Native CPU, memory, disk, network, process and connection collectors; CI sampling checks |
| Linux | x86_64 / amd64 | Native CPU, memory, disk, network, process and connection collectors; CI sampling checks |

All four targets run real collector smoke tests in CI. Interactive desktop acceptance has been performed on macOS Apple Silicon; Windows/Linux desktop interaction and hardware-specific telemetry need device coverage. [Platform collection contract](docs/platforms.md).

## Features

- **Devices** (macOS) groups current Wi-Fi signal/channel/link rate, on-demand nearby-network scans, paired Bluetooth connect/disconnect and default audio output/volume. Network names and scans require Location access; paired devices require Bluetooth access, requested only from their buttons. Available HID battery percentages are matched by device address; unavailable values stay absent. Wi-Fi joining and device power remain in System Settings. Software volume is disabled for outputs that do not support it. Readings refresh in Go every `deviceRefreshSeconds` after the first visit; see [device sources and limitations](docs/device-connectivity.md).
- **External displays** in Devices (macOS) controls hardware brightness and speaker volume on compatible DDC/CI monitors. Enable **Brightness and volume keys** and grant Accessibility access for background shortcuts. Brightness follows the pointer, while volume and mute target the display used for HDMI or DisplayPort audio. Sliders need no Accessibility grant. [Setup and limitations](docs/device-connectivity.md#external-displays).
- **Launcher** in the sidebar manages the global shortcut, file search and index status. The shortcut and ordinary file-search settings are saved automatically. On macOS, matching apps in `/Applications` and `~/Applications` have priority by default. Successful Launcher opens boost apps, files and folders, including on single-letter searches. The local `launcher-usage.json` holds up to 128 paths with weights that halve every seven days. Session-only WeChat paths are excluded. Startup indexing includes iCloud Drive and skips other apps' private directories. Enable **Search WeChat files (this session only)** to include received files; macOS may ask for access. This choice resets when the app quits, and disabling the launcher or file search also turns it off. Press the configured shortcut to search for apps and files in the floating launcher panel. On macOS Sequoia, the shortcut also opens the panel above Launchpad.
  Type an expression such as `11851-64` into the launcher. Press Enter or click the first result to copy it, or press **⌘ Enter** on macOS (**Ctrl+Enter** elsewhere) to open it in Calculator.
  - Press Enter to copy a conversion. Use lowercase `b` for bits and uppercase `B` for bytes. Try `now` for Unix seconds and milliseconds, a 10- or 13-digit timestamp for local time and UTC, `1 GiB to MiB`, `32 F to C`, `255 to hex`, `0xff`, `base64 hello`, `base64 decode aGk=`, `url encode a b` or `url decode a%20b`.
  - Search `:3000` or `port 3000` for TCP listeners. Use `kill 1234` to force quit by name or PID. On macOS and Linux, `quit node` requests a normal exit. Closing a port force quits its owner. Review the name and PID, then press Enter again to confirm or Esc to cancel.
  - On macOS, search a paired device’s name or `bt` to connect or disconnect. `awake` starts an indefinite Keep Awake session or ends the current session. `theme` toggles the system appearance and `lock` requests screen lock. These actions use Bluetooth, Automation or Accessibility access as applicable.
- On macOS, RockshinOps automatically records copied text and PNG, JPEG or TIFF images while running, subject to macOS clipboard access. Select **Clipboard** in the sidebar for the full history and image previews, choose **Clipboard History** in the menu bar, or press **⌘4** in Launcher for up to nine matches. Place the cursor in the destination app before switching to Clipboard. Check the destination shown, then press **Enter** to paste or **Shift+Enter** for plain text in Launcher or the main search field. Use the arrow keys to select a row. Pasting needs Accessibility access and leaves the pasted item on the clipboard. **Copy** or **⌘ Enter** restores without pasting. History order and timestamps stay unchanged. New text entries can retain RTF or HTML alongside plain text within the 64 KiB text budget. Older plain entries and snippets stay plain. Image entries can retain accompanying text within the size limits. Image-only entries support normal paste only. Rich formats can include links and metadata beyond the preview. History survives restarts in `~/Library/Application Support/RockshinOps/clipboard/`. The default budget is 100 distinct items and 256 MiB total, with a 64 MiB per-image limit. The oldest unpinned entries are evicted first. Pin text or images to keep them at the top of history, including after a restart or clearing ordinary history. **Save as Snippet** on a text row keeps an independent copy under a name you choose. Search the **Snippets** view by name or full text and copy the saved text from there. Up to 100 snippets are stored locally. Recording skips files and items marked concealed or transient. Pin records to keep them when clearing unpinned history. Save text as named snippets and find them in the **Snippets** tab.
- On macOS, **Keep Awake** in the menu bar prevents idle system sleep. Optionally check **Keep Display Awake**, then choose Indefinite, 15 or 30 minutes, 1–12 hours, or 24 hours directly. **Custom Time…** accepts minutes or an end date and time. A cup appears in the menu bar while active. Open the menu to see the countdown and end time or the active triggers. You can extend a timer by 15 minutes. Changing the duration preserves the display option.
  - **Keep Awake → Automatic Sessions…** is off by default. Choose a daily local time range (including overnight), one running app, or AC power on a laptop. Match any or all selected conditions. Rules are stored in `keep-awake.json` in the user configuration directory and apply again on launch.
  - Manual sessions take priority until they expire. **End Current Session** is available in both the main tray menu and the session submenu. It releases the system and display requests and pauses matching conditions until they clear and recur or you choose **Resume Automatic Sessions**. Hiding the window keeps sessions running. Quitting ends them. macOS can still lock the screen. Rules cannot wake a sleeping Mac.
  - On a MacBook, **Keep Awake with Lid Closed…** is off by default. Only a manual click during an active session asks for administrator approval. This temporarily disables sleep for the entire Mac. Closing the lid can increase heat and drain the battery. Keep the Mac ventilated and out of bags. RockshinOps checks the change before showing a checkmark and leaves sleep alone if already disabled.
  - Turning the option off, ending the session, timer expiry or quitting restores the previous setting. If power is lost or the privileged process is forcibly stopped, check `SleepDisabled` with `pmset -g`. If it was originally `0` and remains `1` after the session, run `sudo pmset -a disablesleep 0` to restore sleep.
- **Calculator** in the sidebar shows a chronological calculation sheet. Click a number, operator, or reference to highlight it and place the caret at the nearest insertion point. Press Enter or **=** to highlight the answer on the current row. After it is saved, keyboard focus stays on the answer. Each explicit submission creates its own row. Expressions from Launcher wait while an edit or save is in progress. Type again or click blank canvas to open the next row. Editing a saved expression updates its answer and linked results as you type. Switching rows or clicking blank canvas saves a valid edit. Press Esc to cancel it. Select an answer by clicking it or the blank area to its right on the same row. Select an answer or its equality sign, then enter an operator to reference the answer. Delete removes the selected item. Press Backspace or Delete again on an empty expression to remove its row and select the preceding answer. Hold Backspace to remove each answer before erasing its expression. A row without an answer resumes at the end of its expression. Deleting an operator joins the remaining text, so `1+2` becomes `12`. Deleting the equality sign appends the displayed answer to the expression, so `1+2=3` becomes `1+23`. Deleting the answer keeps the original expression. Press Enter to recalculate. After saving, an operator continues from the last result. Editing a linked number turns it into an independent value. References match the color of their source. Adjacent rows stay connected by short curves. Click a distant reference to show its curve. The compact keypad sits at the lower right in wide windows and centers below the calculation sheet in narrow windows. The top-right settings dialog controls grouping and maximum decimal places for Calculator and Launcher, and can clear their shared history after confirmation.
  On macOS, Calculator temporarily selects an enabled Apple English keyboard layout while its window has focus, restoring the previous input source when you leave the page, switch apps, hide the window or quit. A manual input-source change takes precedence. Chinese grouping units (万/亿/兆) share the same small typography in expressions, answers and references.
- **Settings → Silent alerts** offers three independent switches, all off by default. Monitoring continues with the window closed and stops on Quit. macOS may ask for permission on the first notification. Each incident sends one silent system notification. Another alert requires 60 seconds of normal readings first. Restarting the app resets the timers.
  - A process uses at least 90% of one logical core for 60 seconds. Processes crossing the threshold together share one alert naming the busiest process and its PID. Only this switch keeps periodic process sampling active with the window closed.
  - Space available to the current user on the home volume stays below 20 GB (decimal) for 30 seconds.
  - Measured battery discharge reaches at least 25 W for 120 seconds on battery power. Charging, external power and missing wattage suppress this alert. Windows currently lacks this reading.
- **Settings → Show in Sidebar** lets you show or hide Calculator and, on macOS, Clipboard. Both entries default to visible where supported. Hidden tools are still available from Launcher, and Clipboard History remains available from the macOS menu bar.
- Process details support confirmed Quit (SIGTERM on macOS/Linux) and Force Quit (SIGKILL; Windows uses process termination), with process-identity checks and normal OS permissions. A sent request does not guarantee a process has exited.
- **Settings → General → Open at login** controls the system login item. It defaults to enabled on the first launch of the packaged app after installation (also when upgrading from a version without this setting). At login, RockshinOps runs in the menu bar or system tray without opening a window. On macOS, the Dock icon stays hidden until you open RockshinOps from the menu bar or Finder. Closing the window then follows your **Hide Dock icon when closing** setting. Later launches respect changes made in system settings. Development builds do not register login items. If macOS requires approval, allow RockshinOps under System Settings → General → Login Items and retry. Open the installed app once after copying it to Applications to register the login item.
- CPU usage by core, memory composition/pressure/swap, GPU counters, disk capacity and I/O, physical network traffic, battery and available hardware power telemetry. The Sensors page shows CPU/GPU, SSD/NAND and battery temperature maxima with sampled history on supported Macs, categorized channels and fan current/target/minimum/maximum speeds. Temperature values and trend lines use configurable numeric color bands; advanced electrical channels are not displayed. Missing readings are explicit, and fan speeds remain system-controlled. Energy keeps battery and power telemetry alongside sleep assertions and their owning processes.
- View the last minute, 5 minutes, 15 minutes or hour. Hover a hardware chart for the nearest reading, or select **Peak** to follow the highest sample in the visible range. Disk and network charts track each direction separately. Select the same peak again or press Escape to release it. Pause freezes the view while native sampling continues. History lives only in memory for the current session.
- On supported Macs, the CPU and GPU pages show the hottest mapped channel for that component. Select the temperature to open Sensors. Chart readouts pair utilization with the temperature recorded in the same sample when available.
- Searchable process and running-app lists with CPU and physical-memory usage; on-demand TCP/UDP connection snapshots. On macOS, matched sockets include received/sent bytes, sampled download/upload rates and available TCP RTT, with sortable columns. Missing measurements remain unavailable.
- **Connections → Developer ports** lists TCP listeners by port, with exact numeric port/PID search, binding-scope filters, persistent favorites, address copy and process details. On macOS and Windows, closing a port asks you to confirm the process and port, then rechecks the listener and process identity. Favorite chips filter only their port (`:3000`); plain `3000` searches both port and PID. IPv4/IPv6 bindings remain visible, including dual-stack wildcard addresses. Favorites are stored in `ports.json` beside `preferences.json` and start empty. Only currently visible listeners are shown: no result does not establish that a port is free, and a binding does not prove external reachability.
- **Cleanup → Quick Cleanup** scans configured locations in the current user's home directory. Caches, logs and temporary files untouched for 30 days are preselected where supported. Large files directly in Downloads (100 MB and up) and macOS Xcode build caches require manual selection. Filter by category, search by name or path, and review the selected count and size. Confirm to move the batch to the system trash. Changes since the scan and move failures are reported by item.
- **Cleanup → Space analysis** scans the volume holding the home directory once, in parallel, by allocated size. It counts hard links once, skips symbolic links and other volumes, and compares bytes read with the used space for progress. Browse the capacity breakdown, folders, 50 largest files and common cleanup locations without rescanning. Scans can be stopped. Items at least two levels inside the home directory can be moved to the system trash after confirmation. Emptying the configured trash shows a paged list of each item’s disk usage and an estimate that counts shared hard links together. Permanent deletion reads ordinary file contents to verify them again after staging. Cancel to release the review. The receipt lists partial results and the recovery path if an item is retained in a private staging folder.
- On macOS, review installed app bundles and possible associated files found by identifier across home, Library and system temporary/cache directories, and by app name or declared bundle name at filename boundaries at any depth throughout those locations and application directories, then move selected items to the system trash. Common locations appear first while the remaining search runs independently of disk exploration. Apps without a bundle identifier can still be searched by name; canonically equivalent Unicode names match while original paths are preserved. Search has no time or item limit but can be incomplete due to permissions, skipped symbolic links, application bundles, and files whose names do not identify the app; matches may be shared and must be reviewed. Inaccessible locations and OS errors appear in expandable coverage details, separately from app candidates. Running apps must be quit first. System components, other users, arbitrary names and privileged locations may be missed.
- macOS app-uninstall scans show a visible permission guide when access is denied. **Open Full Disk Access** goes directly to the system authorization page and is also available in the installed-app list. Enable RockshinOps there (use **+** to add it if missing), then quit and reopen RockshinOps before searching again. Some system directories may remain restricted.
- Persistent menu bar metrics: disk space, CPU, memory, GPU, network speed and battery. Close the window to keep sampling; use **Quit** to stop. On macOS, **Settings → General → Hide Dock icon when closing** optionally removes the Dock icon while the window is closed; reopening restores it.
- macOS **Menu Bar Management** adds visible, hidden and always-hidden sections, a native overflow/search panel, icon movement, appearance settings and global shortcuts. RockshinOps’ own arrow and metric item can also be dragged in the layout, with positions preserved across restarts. The overflow panel centers under its arrow and shifts inward at screen edges; selecting an item reveals only that icon for you to click manually. **General → Temporary icon duration** defaults to 15 seconds, accepts 5–60 seconds, and keeps items visible while their menu is open. Right-click the arrow to open the app, jump to menu-bar or app settings, refresh icons, search, manage sections or quit. Quit Ice before enabling it. Accessibility permits movement/opening; Screen Recording captures only status-item windows for previews. App-specific accessibility and multi-display limitations are tracked in [STATUS.md](STATUS.md); implementation and local Ice inspection evidence are in [the integration note](docs/menu-bar-management.md).
- English and Simplified Chinese. Settings defaults to **System default** and matches the OS language preferences; unsupported languages fall back to English. Save **中文** or **English** to override. The UI, native menus and tray labels change together.
- A compact macOS-style interface built with Tailwind CSS v4, shared panel/control styles, a disk-space cleanup dashboard, Lucide icons and native app icons on macOS (generic executable icons elsewhere).

CPU/GPU temperature channel mappings cover Intel and Apple M1–M4; channel identities are not physical core identities, and actual availability varies by model. Per-app watt measurements are not implemented. See [sensor sources and limitations](docs/hardware-sensors.md). GPU and system power availability depends on hardware and drivers. Windows supports NVIDIA telemetry through an installed `nvidia-smi`; Linux supports AMD sysfs counters and NVIDIA SMI. The GPU panel shows one device. Linux battery details cover the first system battery in sysfs; Windows uses aggregate system battery status.

## Install

Download the package for your architecture from [Releases](https://github.com/rickyshin93/RockshinOps/releases).

- **macOS:** open the `.dmg` and drag the app to Applications. Starting with the v0.3.10 signing test, GitHub installers and App updates use a fixed project self-signed certificate. Users can leave their keychains as they are. Packages are not notarized. If macOS blocks the initial launch, follow Apple's [instructions for opening an app from an unidentified developer](https://support.apple.com/guide/mac-help/open-a-mac-app-from-an-unknown-developer-mh40616/mac). Upgrading from an older ad-hoc package can require granting Accessibility and Screen Recording again. After enabling Screen Recording, quit and reopen RockshinOps.
- **Windows:** run the `RockshinOps Setup … amd64.exe` installer. It installs for the current user and requires WebView2. Packages are unsigned, so Windows may display a publisher warning.
- **Debian/Ubuntu:** install the `.deb` with `sudo apt install ./rockshinops_…_amd64.deb`; the package declares its GTK/WebKitGTK dependencies. A desktop tray implementation is needed to expose the tray menu.
- **Other Linux desktops:** extract the `.tar.gz` and run `./rockshinops` from the extracted directory. Install GTK 3, WebKitGTK 4.1 and an AppIndicator-compatible tray through your distribution. The archive does not include an installation script.

Each release includes `SHA256SUMS.txt`. Starting with v0.2.1, RockshinOps checks GitHub Releases after launch and daily while running. Use **Settings → Check for Updates…**, the app menu or the tray menu to check manually. The update window shows release notes, downloads with progress, verifies the signature and lets you choose when to relaunch. Installation requires confirmation unless you explicitly opt into automatic installation.

Install v0.2.1 manually once if you currently use v0.2.0. Updates require a writable install location; Linux system packages must be upgraded with the package manager. On macOS, **Settings → Use system proxy for updates** uses the system network proxy after saving; PAC scripts and authenticated proxies are not supported. GitHub must be reachable. Update signing does not change the OS signing/notarization status above.

### macOS local signing

Starting with 0.3.7, you can build and install RockshinOps with a stable, self-signed identity on your Mac. In Keychain Access, create a self-signed Code Signing certificate in your login keychain and trust it for **Code Signing**. Use `security find-identity -v -p codesigning` to find its 40-character fingerprint. Save it in `~/Library/Application Support/RockshinOps/local-signing.json` as `{"fingerprint":"YOUR_CERTIFICATE_FINGERPRINT"}`. Keep the certificate and private key backed up outside the repository.

- `bun run build:local` builds the signed app in `build/local-signed`.
- Quit RockshinOps, then run `bun run install:local` to install that build in `/Applications`.
- For a published upgrade, quit RockshinOps and run `bun run upgrade:local` from the checkout. Pass a version such as `v0.3.7` to select a release explicitly. The command verifies the GitHub archive with the MyGo release public key, signs the app with the pinned local identity, and checks compatibility with the installed signature before replacing it.

Locally signed copies can check for a newer release from Settings, the application menu or the tray. Install updates with the local upgrade command. Public packages use the MyGo updater for both checking and installation. When switching from an ad-hoc package, grant macOS permissions to the locally signed copy once. After you first enable Screen Recording, quit and reopen RockshinOps.

## Develop

Requirements: **Go 1.27.3**, **Bun 1.4.2**, and macOS Command Line Tools for macOS builds. Windows and Linux builds use pure Go; macOS collectors use C/Objective-C system APIs.

```sh
bun install --frozen-lockfile
bun run generate
bun run dev
```

Scripts prefer `.tools/go/bin/go` when present, otherwise the Go on `PATH`. The toolchain is not a runtime dependency.

`bun run dev:web` starts a browser preview. Live native data is available only inside the MyGo desktop app; the ordinary browser preview explicitly reports this limitation.

## Test and build

```sh
bun run test:go
bun run test:web
bun run typecheck
bun run build
```

Build on the target OS; macOS builds require that architecture's native C toolchain. Packages are written under `build/<os>-<arch>/`.

```sh
# Examples, each on its matching runner/host
sh scripts/mygo.sh build -platform darwin/arm64
sh scripts/mygo.sh build -platform darwin/amd64
sh scripts/mygo.sh build -platform windows/amd64
sh scripts/mygo.sh build -platform linux/amd64
```

[GitHub Actions](.github/workflows/build.yml) runs tests and builds all four targets on pushes to `main`, pull requests and manual dispatches. Download per-platform packages from each run's artifacts.

To publish, update `package.json`'s version, commit it, then push the matching `v<version>` tag. Add the matching `## <version>` entry to `CHANGELOG.md`. CI checks the tag, builds and tests every target, verifies signed update manifests/archives, and publishes installers, updates and SHA-256 checksums only after all builds pass. The release job uses the repository's `GITHUB_TOKEN`; tagged builds require the `MYGO_UPDATER_PRIVATE_KEY` repository secret. Pull requests and untagged builds do not receive the signing key.

Tagged macOS builds also require `MACOS_RELEASE_P12` (the base64-encoded project PKCS#12) and `MACOS_RELEASE_P12_PASSWORD`. Keep this identity backed up securely. The runner checks it against [the pinned fingerprint](scripts/macos-release-fingerprint.txt), signs the app before packaging, then verifies that both public packages contain the same signed app. Changing the certificate can require users to grant macOS permissions again.

The public key and release repository are in `mygo.config.ts`. Keep the original private key in a secure backup outside Git: replacing it strands existing installations. For a local signed build, supply it through MyGo's `MYGO_UPDATER_PRIVATE_KEY` credential input; never commit it. Update manifests use the standard `releases/latest/download/update-<platform>.json` feed, with full archives and no delta patches. See [MyGo's update documentation](https://github.com/egoist/mygo/blob/v0.10.0/docs/updates.md).

## Configuration and data

`rockshinops.json` is the single file for the update check interval (`updateIntervalSeconds`, default 86400 seconds), sampling intervals, alert thresholds and durations (`alertRules`), history retention, connection/scan timeouts, scan scope and resource limits. It is embedded in the app, so changes require a rebuild. `defaultAlerts`, `defaultMenuBarItems`, `defaultLanguage`, and `defaultUpdateUseSystemProxy` define first-run preferences. `scanTargets` has separate `darwin`, `windows` and `linux` lists; `~/` paths resolve against the current user home.

User settings are stored at `os.UserConfigDir()/RockshinOps/preferences.json` (on macOS: `~/Library/Application Support/RockshinOps/preferences.json`). Existing settings without a language field follow the system. Invalid settings or failed saves report errors; saved preferences are not silently reset.

Data is read locally. No analytics, remote upload, privileged helper or HTTP IPC server is included. Permission restrictions can result in partial data.

| Metric | Meaning |
| --- | --- |
| CPU | Native counter deltas; system usage is weighted across cores. Process usage uses 100% per logical core and may exceed 100%. |
| Memory | Binary GiB/MiB. macOS uses Mach/sysctl and process `phys_footprint`. Windows/Linux use total minus OS-available memory and process RSS; shared pages can be counted multiple times. Windows swap means page files. |
| Disk capacity | Space writable by the current user on the home directory's volume, decimal MB/GB/TB. Reclaimable space is excluded; APFS shared volumes are not summed. |
| Disk I/O | macOS block-driver counters, Windows fixed-volume counters, Linux hardware block devices excluding partitions and virtual layers. Disabled or inaccessible counters are unavailable; RockshinOps does not enable them in the registry. |
| Network | 64-bit interface counter deltas. macOS sums `en*`; Windows uses the hardware-interface flag; Linux uses sysfs hardware device identity. Virtual interfaces remain separate to avoid duplicate traffic. |
| Connections | Processes and connections preload once after the initial view is idle; page entry shows cached connections while refreshing stale data. Failed refreshes retain the previous list with an error. macOS `lsof` plus two `nettop` samples (`connectionSampleIntervalSeconds`, default 1 second); metrics match unique PID/protocol/local/remote tuples. TCP RTT is the OS-reported round-trip time, not a ping probe. New/reset counters have no rate baseline. Windows connection tables and Linux procfs currently provide socket metadata only. No elevation, remote DNS lookup or outgoing probe. |
| Space analysis | Allocated sizes, without following symlinks or leaving the volume; hard links count once. APFS clones may count more than once and snapshots/purgeable space are not attributed to folders; results are not guaranteed reclaimable space. Windows uses logical sizes. |

## Source layout

- `website/`: bilingual static promotional site, deployed to GitHub Pages by `pages.yml`. English is the default; `/zh/` serves static Chinese HTML. Preview with `python3 -m http.server 4177 --directory website` and open `http://localhost:4177/`. Run `bun run build:website` after editing the website; deployed pages have no CDN or server runtime dependencies.
- `internal/metrics/`, `internal/storage/`: native collection, rates, history and read-only inspection.
- `internal/localization/`: shared English/Chinese catalogs and native translations.
- `main.go`, `preferences.go`, and `tray_publisher.go` handle the desktop lifecycle, preferences, ordered tray updates and typed IPC.
- `file_operations.go` owns review versions, serialized file operations and shared per-item outcomes for Quick Cleanup, Space Analysis and app uninstall.
- `src/`: TypeScript views and React Settings using react-i18next. `src/mygo.ts` is generated.
- `scripts/`, `.github/`: development, packaging and release automation.
- [DESIGN.md](DESIGN.md): interface conventions; [STATUS.md](STATUS.md): current progress and verification limits.

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md). Licensed under [MIT](LICENSE); dependency licenses are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Website and machine-readable documentation

The [English website](https://rickyshin93.github.io/RockshinOps/) and [Chinese website](https://rickyshin93.github.io/RockshinOps/zh/) are static HTML and work without JavaScript. [Product facts in Markdown](https://rickyshin93.github.io/RockshinOps/index.md) and [llms.txt](https://rickyshin93.github.io/RockshinOps/llms.txt) provide concise entry points for AI search and agents. They describe the same features and platform limits shown to people.

Run `bun run build:website` after editing `website/index.html` or `scripts/website-copy.ts`; it regenerates metadata, Chinese HTML, Markdown and `sitemap.xml`. Preview with `python3 -m http.server 4177 --directory website`. GitHub Pages serves this project below `/RockshinOps/`; a project-level `robots.txt` cannot control the host root. The sitemap can be submitted in Google Search Console after ownership verification. These files do not guarantee indexing or AI citations.

## Naming transition (unreleased)

New builds use RockshinOps for the app, executable and installer, with application ID `dev.rockshinops.desktop`. Install the first renamed release manually: older updaters relaunch the former executable path. Existing `LocalOps/preferences.json` and `LocalOps/menu-bar.json` are copied to the RockshinOps settings directory only when their destination is absent; originals are retained. macOS permissions may need to be granted to the renamed app again. Published 0.2.4 artifacts retain their original filenames; use the files actually listed on the release page. The update signing key is unchanged.
