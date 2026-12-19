RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.5.8

- See how power flows between the adapter, battery and Mac in the menu bar panel and Energy. Animated paths change width with measured wattage and respect Reduce Motion.
- See which apps use significant energy over the last 30 seconds. Choose a Low, Medium or High threshold in Energy → Power management. On supported Macs, this uses macOS energy impact and excludes background services.

### 中文

- 菜单栏电池浮窗和能耗页新增动态功率图。连接电源时可查看适配器、电池与 Mac 之间的供电方向，路径粗细随实测功率变化，并支持「减少动态效果」。
- 支持的 Mac 可根据系统最近 30 秒的能耗影响列出高功耗应用和图标，过滤后台服务。在「能耗 → 电源管理」可选择低、中、高三档阈值，默认中档。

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
- **Windows x86_64:** the `rockshinops-setup-0.5.8-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
