# RockshinOps

RockshinOps is a personal desktop system monitor and workspace utility for macOS, Windows, and Linux. It observes real hardware telemetry, manages macOS battery charge and menu bar state, and provides local developer tools without faking unsupported capabilities.

## Language

### Telemetry & Inspection

**Snapshot**:
A point-in-time reading of system metrics, hardware sensors, disk capacity, battery status, and process summaries carrying each metric's real source and unavailable state.
_Avoid_: Telemetry payload, stats object, metrics blob

**History**:
The rolling in-memory sequence of past Snapshots retained over the configured window, preserving measurement gaps and sleep breaks rather than interpolating zeros.
_Avoid_: Time series cache, chart data

**Disk Capacity**:
Bytes currently writable by the active user on the target volume, reported in decimal units without summing shared APFS container volumes.
_Avoid_: Free space, disk size

**Listener**:
A live TCP listening socket discovered from the operating system together with its sampled process identity at inspection time.
_Avoid_: Open port, service port

### Battery & Power

**Charge Policy**:
The user-controlled battery charge limit session (target percentage, original restore limit, and temporary full-charge top-up) active while charge management is enabled.
_Avoid_: Battery setting, charger config

**Power Mode**:
The operating system's battery power profile (Low Power, Automatic, or High Power) and the app's recorded restore target when toggled on battery power.
_Avoid_: Energy saver, battery throttle

**Charge Helper**:
The signed macOS background LaunchDaemon registered with the OS to execute privileged charge-limit and power-mode writes on behalf of the console user.
_Avoid_: Daemon, root service, privilege script

### Menu Bar Management

**Menu Bar Section**:
One of the three logical regions governing status-item visibility on macOS: Visible, Hidden, or Always Hidden.
_Avoid_: Zone, group, bucket

**Temporary Reveal**:
A short-lived state in which a hidden status item is brought into view for user interaction and automatically restored to its Menu Bar Section afterward.
_Avoid_: Peek, popup toggle

**Tray Projection**:
The desired rendered state of RockshinOps' own primary and battery status-bar items derived from the latest Snapshot, Preferences, and Charge Policy.
_Avoid_: Tray frame, icon cache

### Workspace & Storage

**Preferences**:
User-owned application settings persisted in RockshinOps' user configuration directory, falling back to embedded first-run defaults.
_Avoid_: Config, app settings, options

**Storage Review**:
A verified, user-approved set of files or macOS application leftovers staged for safe movement to the system trash.
_Avoid_: Cleanup batch, delete queue

**Launcher**:
The global quick-search panel that queries local applications, indexed files, clipboard entries, quick actions, and live calculations.
_Avoid_: Spotlight clone, command palette

**Capture Session**
One screenshot operation from the shortcut or tray through frozen display selection and annotation to copy, save, pin or cancellation. OCR, translation and QR previews stay within the session. Scrolling capture temporarily makes the selected area live and joins overlapping frames for copy or save.

**Screen Pin**
An independent floating bitmap of a rendered selection. It can be moved, saved or copied after its capture session ends.

**Calculation Sheet**:
An ordered ledger of arithmetic expressions, results, and row references edited interactively or committed from the Launcher.
_Avoid_: Calc history, formula list
