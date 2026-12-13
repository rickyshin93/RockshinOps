RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.4.0

- Use Launcher to convert units, timestamps and numbers. On macOS, paste clipboard history directly or as plain text, switch appearance and control paired Bluetooth devices.
- Set independent silent alerts for sustained CPU use, low writable disk space and high battery drain. All three start off.
- On macOS, schedule Keep Awake by time, running app or AC power. Keep the display awake separately. Closed-lid sessions require explicit approval each time.
- Adjust brightness and speaker volume on compatible external displays from Devices on macOS, with optional media key controls.
- Keep manual uninstall selections limited to the files you checked. Improve scan cancellation, settings recovery, calculator previews and process and connection readings.
- Introduce the blue waveform icon for RockshinOps.

### 中文

- 启动器支持单位、时间戳和进制转换。macOS 可直接粘贴剪贴板历史或粘贴纯文本，也可切换系统外观、连接或断开已配对的蓝牙设备。
- 新增持续高 CPU 占用、磁盘可写空间不足和电池高耗电三种静默提醒，默认关闭，可分别启用。
- macOS 可按时段、运行中的应用或接电状态自动保持唤醒，也可单独保持屏幕常亮。合盖唤醒每次都需要手动授权。
- macOS 设备页可调节兼容外接显示器的亮度和扬声器音量，也可启用亮度、音量快捷键。
- 卸载时逐项勾选只包含已选路径，修复扫描停止、设置保存失败后的恢复、计算器关联预览和进程与连接数据显示问题。
- RockshinOps 启用蓝色波形图标。

### Upgrade notice / 升级说明

Old LocalOps installations require a manual installation of RockshinOps because their updater relaunches the old executable path. Linux system packages should be updated through the package manager.

旧 LocalOps 用户需手动安装 RockshinOps；Linux 系统软件包请通过包管理器更新。

On macOS, upgrading from an ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen RockshinOps after enabling Screen Recording. The project certificate is included in the app signature. If macOS blocks the initial launch, follow [Apple's Open Anyway instructions](https://support.apple.com/en-us/102445).

macOS 从临时签名包升级后可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开。用户无需导入证书。若系统拦截首次启动，请按 [Apple 说明](https://support.apple.com/zh-cn/102445)选择「仍要打开」。

### Downloads

- **macOS Apple Silicon:** the `arm64.dmg` file.
- **macOS Intel:** the `amd64.dmg` file.
- **Windows x86_64:** the `rockshinops-setup-0.4.0-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
