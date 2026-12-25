RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.5.20

- On macOS 27, adjacent icons are less likely to be mistaken for icons outside the menu bar. RockshinOps waits for positions to settle, makes room by collapsing expanded groups when needed, and checks the order after each move.
- Releasing outside a section cancels the drag. If a move fails, RockshinOps tries to restore the previous layout and keeps the error visible. Icons moved into a hidden section keep the order shown in the preview.
- Search keeps the selected icon as results change. If it disappears, pressing Return no longer opens another app. Fixed missing or incorrect previews on vertically stacked displays.
- Fixed early dismissal of Control Center popovers, stale menu bar readings after changing settings and lost color changes during a save.

### 中文

- 修复了 macOS 27 上相邻图标被误判为超出菜单栏、导致拖不动的问题。移动前会等图标位置稳定，必要时先收起已展开的分区腾出空间，移动后再核对实际顺序。
- 在分区外松手会取消拖动。移动失败时会尝试恢复原布局，错误提示不会再被后台刷新清掉。移入隐藏分区的图标顺序与预览一致。
- 搜索结果刷新后仍选中原来的图标。若图标消失，按回车不会误开其他应用。修复了显示器上下排列时预览缺失或截错屏幕的问题。
- 修复了控制中心弹窗提前收起、更改设置后菜单栏仍显示旧读数，以及连续选色时最后一次修改未保存的问题。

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
- **Windows x86_64:** the `rockshinops-setup-0.5.20-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

Restoring the saved limit after a real Mac restart, Low Power Mode switching and restoration on hardware, physical unplug and charge restart timing, repair of an installed public helper, one-time authorization on hardware, charging cutoff from below the target, sleep/wake, full or unplug recovery and permission changes require further hardware verification. This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
