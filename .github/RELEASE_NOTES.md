RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.5.21

- Fixed recovery of charging limits, window reopening after a canceled quit, and repeated process actions during tab changes.
- Fixed app uninstall review when files change, concurrent settings writes, stale device and Launcher results, and clipboard history reappearing after being cleared.
- Improved overview charts, large tables, Launcher searches, network sampling and menu bar updates. Reduced the macOS app size.

### 中文

- 修复充电上限恢复、取消退出后窗口重开，以及切换标签时进程操作可能重复执行的问题。
- 修复卸载审查期间文件变化、设置并发写入、设备和启动器结果过期，以及清空后的剪贴板记录重新出现的问题。
- 优化概览图表、大型列表、启动器搜索、网络采样和菜单栏更新，缩小 macOS 应用体积。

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
- **Windows x86_64:** the `rockshinops-setup-0.5.21-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Restoring the saved limit after a real Mac restart, Low Power Mode switching and restoration on hardware, physical unplug and charge restart timing, repair of an installed public helper, one-time authorization on hardware, charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
