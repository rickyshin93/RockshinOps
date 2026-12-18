RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.4.7

- Support macOS 15–27 in a single package: pin the minimum macOS deployment target to 15.0 and dispatch the menu bar manager backend by OS version at runtime.
- Add an Accessibility (`AXExtrasMenuBar`) owner-attribution fallback for macOS 26 when Control Center reports placeholder names for third-party menu bar items.
- Add a macOS 27 `MenuBarAgent` menu bar backend using Accessibility discovery, dynamically loaded `MenuBarClientCore` allowlist hiding with explicit rejection errors, layer-24 icon cropping, and app icon / SF Symbol fallbacks.

### 中文

- 单安装包兼容 macOS 15–27：显式固定最低部署版本为 macOS 15.0，并在运行时按系统版本分流菜单栏管理后端。
- 为 macOS 26 增加辅助功能（`AXExtrasMenuBar`）归属回退，恢复被控制中心报告为占位名的第三方菜单栏图标归属。
- 为 macOS 27 新增 `MenuBarAgent` 菜单栏后端，支持通过辅助功能发现图标、按需动态加载 `MenuBarClientCore` 执行隐藏并在被拒时显式报错、layer-24 图标裁剪以及应用图标／SF Symbol 回退。

### Upgrade notice / 升级说明

Old LocalOps installations require a manual installation of RockshinOps because their updater relaunches the old executable path. Linux system packages should be updated through the package manager.

旧 LocalOps 用户需手动安装 RockshinOps；Linux 系统软件包请通过包管理器更新。

On macOS, upgrading from an ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen RockshinOps after enabling Screen Recording. The project certificate is included in the app signature. If macOS blocks the initial launch, follow [Apple's Open Anyway instructions](https://support.apple.com/en-us/102445).

macOS 从临时签名包升级后可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开。用户无需导入证书。若系统拦截首次启动，请按 [Apple 说明](https://support.apple.com/zh-cn/102445)选择「仍要打开」。

### Downloads

- **macOS Apple Silicon:** the `arm64.dmg` file.
- **macOS Intel:** the `amd64.dmg` file.
- **Windows x86_64:** the `rockshinops-setup-0.4.7-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
