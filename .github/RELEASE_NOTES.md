RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.6.2

- Before selecting a region on macOS, use the magnifier to see the pixel coordinates and color. Press Shift to switch between RGB and HEX, then ⌘C to copy the color. After selection, ⌘C copies the screenshot. Dragging a selection now redraws only the areas that change.
- Screenshot arrows on macOS now have thicker, tapered shafts and larger, rounded heads. The three weights remain distinct even on short arrows.
- Pinned screenshots now fill a rounded window. Drag the image to move it. Hover to reveal the close button in the upper-right corner.
- Right-click a pin to copy, save or close it. Copy and Save preserve the entire screenshot, including the corners, without the border or close button.

### 中文

- macOS 框选前，放大镜显示十字线、像素坐标和色值。按 Shift 切换 RGB 与 HEX，按 ⌘C 复制色值。框选后按 ⌘C 仍然复制截图。拖动选区时只重绘变化区域，减少卡顿。
- macOS 截图箭头加粗，箭杆从尾部向前逐渐变宽，箭头更大，尖端和两侧改为圆角。短箭头也能区分细、中、粗三档。
- 贴图取消底部工具栏，图片铺满圆角窗口。拖动图片可移动，鼠标移入时右上角显示关闭按钮，悬停按钮时变红。
- 右键点击贴图可复制、保存或关闭。复制和保存保留截图的完整四角，不会带上边框或关闭按钮。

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
- **Windows x86_64:** the `rockshinops-setup-0.6.2-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Screenshot tests used synthetic images and offscreen macOS windows with real Vision recognition and simulated translation responses. Pin shadows and pointer interaction on a live desktop, scrolling capture, translation with downloaded language packs, Screen Recording, multiple displays, input methods and focus changes still need device testing.

Restoring the saved limit after a real Mac restart, Low Power Mode switching and restoration on hardware, physical unplug and charge restart timing, repair of an installed public helper, one-time authorization on hardware, charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
