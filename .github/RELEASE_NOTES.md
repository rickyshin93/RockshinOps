RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.5.13

- The macOS menu bar now refreshes when the power source changes. The plug and lightning bolt sit beside the battery gauge. The color style uses green for charging, blue for plugged in without charging, and a monochrome fill on battery power. Low battery and Low Power Mode colors still take priority when applicable.
- On supported Apple silicon Macs, RockshinOps reads live AppleSMC current and power to keep the charging indicator and power flow in sync when macOS battery readings lag.
- Energy and the battery panel now show when the Mac is waiting to resume charging and when Optimized Battery Charging pauses below your manual limit. Your macOS charging settings stay unchanged.

### 中文

- 修复插拔电源后菜单栏电池图标更新慢、插头和闪电遮挡电量的问题。「macOS 彩色」在充电时显示绿色，接电未充时显示蓝色，使用电池时显示黑白色，保留低电量和低电量模式的颜色提示。
- 支持的 Apple 芯片 Mac 直接读取 AppleSMC 的实时电流和功率，减少系统电池读数滞后导致的充电标识和功率流向误报。
- 「能耗」和电池浮窗会提示正在等待系统恢复充电。若「优化电池充电」提前暂停充电，会同时显示暂停电量和手动上限，保留原有 macOS 充电设置。

### Upgrade notice / 升级说明

Old LocalOps installations require a manual installation of RockshinOps because their updater relaunches the old executable path. Linux system packages should be updated through the package manager.

旧 LocalOps 用户需手动安装 RockshinOps；Linux 系统软件包请通过包管理器更新。

A new charge helper registration can require a one-time approval in System Settings after switching signing certificates.

更换签名证书后，新的限充助手可能需要在系统设置中重新批准一次。

On macOS, upgrading from an ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen RockshinOps after enabling Screen Recording. The project certificate is included in the app signature. If macOS blocks the initial launch, follow [Apple's Open Anyway instructions](https://support.apple.com/en-us/102445).

macOS 从临时签名包升级后可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开。用户无需导入证书。若系统拦截首次启动，请按 [Apple 说明](https://support.apple.com/zh-cn/102445)选择「仍要打开」。

### Downloads

- **macOS Apple Silicon:** the `arm64.dmg` file.
- **macOS Intel:** the `amd64.dmg` file.
- **Windows x86_64:** the `rockshinops-setup-0.5.13-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Physical unplug and charge restart timing, repair of an installed public helper, one-time authorization on hardware, charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
