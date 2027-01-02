RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.6.0

- On macOS 15 or later, enable **Settings → Screenshots and pins** and allow Screen Recording. Use the default shortcut ⌥A or choose **Take Screenshot…** from the menu bar to capture a window or region.
- Mark up the selection with shapes, arrows, text, numbered steps, blur or pixelation. Copy it, save it as PNG or JPEG, or pin a floating copy above other windows.
- Use **Image to text** to recognize text on your Mac. Edit the result and copy a selection or the entire text. Recognition uses Apple Vision and works offline.

### 中文

- macOS 15 及以上版本新增「设置 → 截图与贴图」，默认关闭。启用并允许屏幕录制后，按默认快捷键 ⌥A 或从菜单栏选择「截取屏幕…」，即可点选窗口或框选区域。
- 支持形状、箭头、文字、序号、模糊和马赛克等标注。可复制、保存为 PNG 或 JPEG，也可贴在其他窗口上方。
- 「提取文字」使用 Apple Vision 在本机离线识别。可编辑识别结果，复制选中文字或全文。

### Upgrade notice / 升级说明

Old LocalOps installations require a manual installation of RockshinOps because their updater relaunches the old executable path. Linux system packages should be updated through the package manager.

旧 LocalOps 用户需手动安装 RockshinOps；Linux 系统软件包请通过包管理器更新。

A different daemon from an older release, a signing certificate change or a revoked approval may require **Repair helper** or approval in System Settings.

旧版助手程序不同、签名证书更换或原有授权已撤销时，可能需要点「修复助手」或在系统设置中批准。

On macOS, upgrading from an ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen RockshinOps after enabling Screen Recording. The project certificate is included in the app signature. If macOS blocks the initial launch, follow [Apple's Open Anyway instructions](https://support.apple.com/en-us/102445).

macOS 从临时签名包升级后可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开。用户无需导入证书。若系统拦截首次启动，请按 [Apple 说明](https://support.apple.com/zh-cn/102445)选择「仍要打开」。

### Downloads

- **macOS Apple Silicon:** the `arm64.dmg` file.
- **macOS Intel:** the `amd64.dmg` file.
- **Windows x86_64:** the `rockshinops-setup-0.6.0-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Screenshot and OCR tests used synthetic images and offscreen macOS windows. Live Screen Recording, multiple displays, input methods and focus changes still need device testing.

Restoring the saved limit after a real Mac restart, Low Power Mode switching and restoration on hardware, physical unplug and charge restart timing, repair of an installed public helper, one-time authorization on hardware, charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
