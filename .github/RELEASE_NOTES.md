RockshinOps is a local desktop system monitor with persistent menu bar metrics, English/Chinese UI, process and app inspection, disk space analysis, selected cleanup and macOS app removal.

### Changes in v0.4.8

- Strip the opaque frosted menu bar backdrop from macOS 27 layer-24 `MenuBarAgent` captures, adapt the menu bar layout strip and fallback icons to light and dark menu bars, and replace the menu bar toggle icon with native SF Symbol chevrons (`chevron.left` / `chevron.right`).
- Filter macOS 27's built-in overflow indicator (`«`) and avoid capturing overflowed apps as repeated chevrons, using 2x Retina app icons / SF Symbols until space frees up and automatically recapturing after hiding or expanding.
- Exclude RockshinOps' own toggle button from the visible menu bar item list, match camelCase system item identifiers such as `screenMirroring` and `primaryBentoBox`, and keep `Spotlight` on the visibility allowlist.

### 中文

- 去除 macOS 27 layer-24 `MenuBarAgent` 菜单栏截图自带的不透明灰底方块，使布局条与回退图标自动适配浅色／深色系统菜单栏，并将菜单栏切换图标更换为原生 SF Symbol 箭头（`chevron.left` ／ `chevron.right`）。
- 过滤 macOS 27 原生刘海溢出按钮 `«` 并跳过折叠区错误裁剪，溢出期间显示 2x Retina 应用图标／SF Symbol，隐藏或展开腾出空间后自动补采真实菜单栏图标。
- 从「可见」列表中排除 RockshinOps 自身切换按钮，大小写不敏感匹配驼峰系统项标识（如 `screenMirroring`、`primaryBentoBox`），并将 `Spotlight` 纳入白名单防止误隐藏。

### Upgrade notice / 升级说明

Old LocalOps installations require a manual installation of RockshinOps because their updater relaunches the old executable path. Linux system packages should be updated through the package manager.

旧 LocalOps 用户需手动安装 RockshinOps；Linux 系统软件包请通过包管理器更新。

On macOS, upgrading from an ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen RockshinOps after enabling Screen Recording. The project certificate is included in the app signature. If macOS blocks the initial launch, follow [Apple's Open Anyway instructions](https://support.apple.com/en-us/102445).

macOS 从临时签名包升级后可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开。用户无需导入证书。若系统拦截首次启动，请按 [Apple 说明](https://support.apple.com/zh-cn/102445)选择「仍要打开」。

### Downloads

- **macOS Apple Silicon:** the `arm64.dmg` file.
- **macOS Intel:** the `amd64.dmg` file.
- **Windows x86_64:** the `rockshinops-setup-0.4.8-amd64.exe` installer.
- **Linux x86_64:** the `.deb` package or `.tar.gz` archive (extract and run `./rockshinops`; no install script is included).
- `SHA256SUMS.txt` contains checksums for all packages. `update-*.json` and the macOS/Windows `.tar.gz` files are consumed by the updater; choose the installers above for manual installation.

### Platform status

System collectors are implemented for macOS, Windows and Linux. All four native CI runners sample CPU, memory, disk, network, processes and a known TCP socket. Interactive desktop acceptance has been performed on macOS Apple Silicon; interactive Windows/Linux desktop verification remains device-dependent.

This release has not completed interactive Windows/Linux acceptance, multi-display/fullscreen and sleep/wake coverage, or every macOS tray/third-party menu interaction.

GPU support: macOS IOKit, Linux AMD sysfs or NVIDIA SMI, Windows NVIDIA SMI. Drivers must expose the relevant counters. Missing GPU, battery or power telemetry is shown as unavailable. Linux displays the first system battery; Windows uses system battery status.

macOS packages are self-signed and not notarized. Windows packages are unsigned. Operating systems may require explicit approval to open downloaded apps. Update archives are signed independently of OS code signing.

Language defaults to the system preference. Choose **System default / 中文 / English** in Settings; changes are saved automatically. Review is required before moving selected items to the system trash. Emptying the trash requires explicit confirmation; process termination requires a separate confirmation naming the process and PID.

See the repository README for installation, dependencies and measurement details.
