RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.6.3

- On macOS 15 or later, enable screenshots in Settings and press ⌥⇧R to select a region for **MP4 or GIF recording**. Pause and resume, trim the recording in the preview, then save or copy it. MP4 supports system audio and microphone input. Camera and microphone access are optional and off by default.
- Start a scrolling screenshot from the menu bar or the capture toolbar. Scroll in either direction or use automatic scrolling with Accessibility permission. Preview the stitched image and add arrows, shapes, brush strokes or pixelation before saving.
- The magnifier follows the pointer more closely and long screenshots update the preview incrementally. GIF export now encodes one frame at a time to reduce peak memory use.
- Changing displays keeps the selected capture mode. Ending a paused recording protects the clips while they are joined. Scrolling screenshots wait for you to finish drawing a redaction before allowing export.

### 中文

- macOS 15 及以上可在「设置 → 截图与贴图」启用截图，按 ⌥⇧R 框选区域，选择 **MP4 或 GIF 录屏**。录制中可暂停、继续，结束后可预览、裁剪、保存或复制。MP4 支持录入系统声音和麦克风，摄像头与麦克风默认关闭。
- 从菜单栏或截图顶部选择「滚动截图」，可向上或向下手动滚动，授予辅助功能权限后也可自动向下滚动。侧边实时预览长图，保存前可添加箭头、形状、画笔或马赛克。
- 放大镜跟随鼠标更及时，滚动截图只更新预览中变化的部分。GIF 改为逐帧编码，降低导出时的内存占用。
- 跨屏重新框选时保留当前模式。结束暂停中的录屏时，合并过程会保护已录片段。长图打码期间会暂时禁用导出，防止遗漏正在绘制的遮挡。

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
- **Windows x86_64:** the `rockshinops-setup-0.6.3-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Capture tests used synthetic images and video, offscreen macOS windows, real Vision recognition and simulated translation responses. Live camera and audio capture and pasting recorded clips into other apps still need device testing. Pin shadows and pointer interaction on a live desktop, scrolling capture, translation with downloaded language packs, Screen Recording, multiple displays, input methods and focus changes still need device testing.

Restoring the saved limit after a real Mac restart, Low Power Mode switching and restoration on hardware, physical unplug and charge restart timing, repair of an installed public helper, one-time authorization on hardware, charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
