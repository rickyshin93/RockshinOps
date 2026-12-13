RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.4.3

- Customize the Launcher with five themes plus adjustable panel width, text size, corner radius and background separation, previewed live over a light window in Settings.
- Refresh the Launcher search field, clipboard-mode icon and result shortcut hints.
- On macOS, the Dock icon now follows the main window: it appears while the window is open and hides when the window closes or hides. The separate "Hide Dock icon when closing" setting is removed.
- Improve the macOS menu bar overflow panel with real icons, titles and section labels, and keep fixed system icons such as Control Center, Clock and Siri in place.
- Update MyGo to 0.11.1 and refresh frontend dependencies.

### 中文

- 启动器新增五种主题，并可分别调整面板宽度、文字大小、圆角和背景分离度，设置页提供浅色窗口上的实时预览。
- 更新启动器搜索框、剪贴板模式图标和结果行快捷键提示的视觉呈现。
- macOS 的程序坞图标现在跟随主窗口显隐：窗口打开时显示，关闭或隐藏时自动隐藏；原「关闭时隐藏程序坞图标」设置已移除。
- 改进 macOS 菜单栏展开栏：搜索结果显示真实图标、名称和分区标签，控制中心、时钟、Siri 等固定系统图标不再可移动。
- 升级 MyGo 至 0.11.1 并更新前端依赖。

### Upgrade notice / 升级说明

Old LocalOps installations require a manual installation of RockshinOps because their updater relaunches the old executable path. Linux system packages should be updated through the package manager.

旧 LocalOps 用户需手动安装 RockshinOps；Linux 系统软件包请通过包管理器更新。

On macOS, upgrading from an ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen RockshinOps after enabling Screen Recording. The project certificate is included in the app signature. If macOS blocks the initial launch, follow [Apple's Open Anyway instructions](https://support.apple.com/en-us/102445).

macOS 从临时签名包升级后可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开。用户无需导入证书。若系统拦截首次启动，请按 [Apple 说明](https://support.apple.com/zh-cn/102445)选择「仍要打开」。

### Downloads

- **macOS Apple Silicon:** the `arm64.dmg` file.
- **macOS Intel:** the `amd64.dmg` file.
- **Windows x86_64:** the `rockshinops-setup-0.4.3-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
