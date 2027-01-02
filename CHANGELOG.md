# Changelog

## 0.6.3

- On macOS 15 or later, enable screenshots in Settings and press ⌥⇧R to select a region for **MP4 or GIF recording**. Pause and resume, trim the recording in the preview, then save or copy it. MP4 supports system audio and microphone input. Camera and microphone access are optional and off by default.
- Start a scrolling screenshot from the menu bar or the capture toolbar. Scroll in either direction or use automatic scrolling with Accessibility permission. Preview the stitched image and add arrows, shapes, brush strokes or pixelation before saving.
- The magnifier follows the pointer more closely and long screenshots update the preview incrementally. GIF export now encodes one frame at a time to reduce peak memory use.
- Changing displays keeps the selected capture mode. Ending a paused recording protects the clips while they are joined. Scrolling screenshots wait for you to finish drawing a redaction before allowing export.

### 中文

- macOS 15 及以上可在「设置 → 截图与贴图」启用截图，按 ⌥⇧R 框选区域，选择 **MP4 或 GIF 录屏**。录制中可暂停、继续，结束后可预览、裁剪、保存或复制。MP4 支持录入系统声音和麦克风，摄像头与麦克风默认关闭。
- 从菜单栏或截图顶部选择「滚动截图」，可向上或向下手动滚动，授予辅助功能权限后也可自动向下滚动。侧边实时预览长图，保存前可添加箭头、形状、画笔或马赛克。
- 放大镜跟随鼠标更及时，滚动截图只更新预览中变化的部分。GIF 改为逐帧编码，降低导出时的内存占用。
- 跨屏重新框选时保留当前模式。结束暂停中的录屏时，合并过程会保护已录片段。长图打码期间会暂时禁用导出，防止遗漏正在绘制的遮挡。

## 0.6.2

- Before selecting a region on macOS, use the magnifier to see the pixel coordinates and color. Press Shift to switch between RGB and HEX, then ⌘C to copy the color. After selection, ⌘C copies the screenshot. Dragging a selection now redraws only the areas that change.
- Screenshot arrows on macOS now have thicker, tapered shafts and larger, rounded heads. The three weights remain distinct even on short arrows.
- Pinned screenshots now fill a rounded window. Drag the image to move it. Hover to reveal the close button in the upper-right corner.
- Right-click a pin to copy, save or close it. Copy and Save preserve the entire screenshot, including the corners, without the border or close button.

### 中文

- macOS 框选前，放大镜显示十字线、像素坐标和色值。按 Shift 切换 RGB 与 HEX，按 ⌘C 复制色值。框选后按 ⌘C 仍然复制截图。拖动选区时只重绘变化区域，减少卡顿。
- macOS 截图箭头加粗，箭杆从尾部向前逐渐变宽，箭头更大，尖端和两侧改为圆角。短箭头也能区分细、中、粗三档。
- 贴图取消底部工具栏，图片铺满圆角窗口。拖动图片可移动，鼠标移入时右上角显示关闭按钮，悬停按钮时变红。
- 右键点击贴图可复制、保存或关闭。复制和保存保留截图的完整四角，不会带上边框或关闭按钮。

## 0.6.1

- On macOS 15 or later, enable **Settings → Screenshots and pins** and press ⌥A. The redesigned toolbar adds a straight line, separate blur and pixelation controls, and a watermark. Drag the six-dot handle to move the toolbar or click it for more tools.
- Start a scrolling capture before marking up the selection. Scroll down slowly, then copy or save the tall image. You can also read a QR code or translate selected text. macOS may ask to download a translation language pack.
- The text preview now opens at the first line and wraps long text. If Apple Vision fails to start its text reader, recognition can recover once using another supported revision with the same languages. This also applies to screenshot translation.

### 中文

- macOS 15 及以上版本在「设置 → 截图与贴图」启用后，按 ⌥A 即可截图。新版工具栏增加了直线和水印，模糊与马赛克可分别选择。拖动六点手柄可移动工具栏，单击可展开更多工具。
- 标注前可选择「滚动截图」，缓慢向下滚动后复制或保存长图。也可识别二维码、翻译选区文字，首次翻译时系统可能提示下载语言包。
- 修复了「提取文字」首行显示不全的问题，长文本会自动换行。针对 Apple Vision 文字识别引擎偶发的启动失败，提取文字和翻译截图会保留原语言设置，改用系统支持的另一版识别引擎再试一次。

## 0.6.0

- On macOS 15 or later, enable **Settings → Screenshots and pins** and allow Screen Recording. Use the default shortcut ⌥A or choose **Take Screenshot…** from the menu bar to capture a window or region.
- Mark up the selection with shapes, arrows, text, numbered steps, blur or pixelation. Copy it, save it as PNG or JPEG, or pin a floating copy above other windows.
- Use **Image to text** to recognize text on your Mac. Edit the result and copy a selection or the entire text. Recognition uses Apple Vision and works offline.

### 中文

- macOS 15 及以上版本新增「设置 → 截图与贴图」，默认关闭。启用并允许屏幕录制后，按默认快捷键 ⌥A 或从菜单栏选择「截取屏幕…」，即可点选窗口或框选区域。
- 支持形状、箭头、文字、序号、模糊和马赛克等标注。可复制、保存为 PNG 或 JPEG，也可贴在其他窗口上方。
- 「提取文字」使用 Apple Vision 在本机离线识别。可编辑识别结果，复制选中文字或全文。

## 0.5.31

- Keep the macOS charge daemon compatible with approved v0.5.30 installations. Release checks now verify the daemon code hashes and launch settings on Apple silicon and Intel.
- A failed connection check leaves the registration in place. Only an explicit repair can replace it.

### 中文

- macOS 限充助手沿用 v0.5.30 已批准的后台服务。发布时核对 Apple 芯片和 Intel 版的服务代码哈希与启动配置。
- 连接检查失败时保留已有注册，仅在手动修复时重新注册助手。

## 0.5.30

- Preserve a working approved charging helper during upgrades and repair confirmed launch failures without repeating a charge write.
- Check active charge limits and actual charging state in the background, and apply a pending edit after helper approval.
- Restore charge limits after top-up, unplugging and reconnecting, and fix menu bar overflow icon scaling.

### 中文

- 升级时保留可用的已批准限充助手，确认启动失败时修复，避免重复写入。
- 在后台核对系统限充策略和实际充电状态，助手批准后应用等待中的修改。
- 修复临时充满、拔插电源后的限充恢复及菜单栏溢出图标缩放。

## 0.5.29

- The new app icon pairs a dark waveform with a blue sample point on white. The sidebar shows the same waveform on a transparent background.

### 中文

- 应用图标换成白底、墨黑波形和蓝色采样点。侧栏沿用相同波形，背景透明。

## 0.5.28

- On Macs with two independent charging switches, RockshinOps now detects when another tool keeps charging paused after it quits. The Energy page and battery panel explain how to release the hold. RockshinOps keeps your chosen limit and resumes managing it when the hold ends.
- Fixed missing connection traffic on macOS 15 when `nettop` reports a UDP socket without addresses. Other connections keep their transfer rates.

### 中文

- 部分 Mac 有两组独立的充电开关。其他工具退出后仍暂停充电时，能耗页和电池浮窗会提示如何解除。RockshinOps 保留原上限，冲突解除后自动恢复限充。
- 修复 macOS 15 上 `nettop` 返回无地址 UDP 记录导致整轮流量采集失败的问题，其他连接可正常显示传输速率。

## 0.5.27

- Fixed menu bar collapse, right-click behavior, missing panel items, saved icon positions and layout recovery on macOS.
- Improved battery charge-limit recovery after interruptions, helper outages and external changes, and protected active sessions when removing the helper.
- Fixed Launcher Bluetooth refresh, external display slider drafts and app shutdown when menu bar cleanup stalls.

### 中文

- 修复 macOS 菜单栏收起、右键菜单、面板图标丢失、图标位置和布局恢复问题。
- 改进限充中断、助手离线和外部修改后的恢复，并在移除助手时保护正在进行的限充会话。
- 修复启动器蓝牙刷新、外接显示器滑块状态和菜单栏清理卡住时的退出问题。

## 0.5.26

- Fixed missing input method icons and hidden sibling buttons on macOS 27. Input source previews update with the selected keyboard.
- Fixed monochrome menu bar previews on light and dark backgrounds, while preserving color artwork and transparent edges.
- Keep saved hidden icon order when applications quit and show an identifiable label if an image is unavailable.

### 中文

- 修复 macOS 27 输入法图标和同一应用的多个隐藏图标丢失的问题，输入法预览随当前输入源更新。
- 修复菜单栏单色图标在深浅背景下的显示颜色，保留彩色图标和透明边缘。
- 应用退出后保留隐藏图标顺序，无法读取图像时显示可识别的名称缩写。

## 0.5.25

- Fixed unwanted gray backgrounds around some hidden menu bar icons on macOS 27, preserving original transparent artwork when available.

### 中文

- 修复 macOS 27 隐藏菜单栏中部分应用图标出现灰色底框的问题，优先保留原始图标的透明背景。

## 0.5.24

- Fixed an approved macOS charge helper becoming unreachable after an app update. RockshinOps refreshes stale registrations when the helper is idle.
- Fixed recovery from an unconfirmed charging request, preserving the current limit and making helper repair available without repeating the request.

### 中文

- 修复应用更新后已批准的 macOS 限充助手可能无法连接的问题，助手空闲时自动更新过期登记。
- 修复限充请求结果未确认时的恢复流程，保留当前上限和助手修复入口，避免重复执行请求。

## 0.5.23

- Fixed menu bar management failing to enable and incorrectly reporting missing Accessibility permission on macOS after upgrading to 0.5.22.

### 中文

- 修复升级至 0.5.22 后，macOS 菜单栏管理无法启用及辅助功能权限状态显示错误的问题。

## 0.5.22

- Fixed recovery of charging limits, window reopening after a canceled quit, and repeated process actions during tab changes.
- Fixed app uninstall review when files change, concurrent settings writes, stale device and Launcher results, and clipboard history reappearing after being cleared.
- Improved overview charts, large tables, Launcher searches, network sampling and menu bar updates. Reduced the macOS app size.

### 中文

- 修复充电上限恢复、取消退出后窗口重开，以及切换标签时进程操作可能重复执行的问题。
- 修复卸载审查期间文件变化、设置并发写入、设备和启动器结果过期，以及清空后的剪贴板记录重新出现的问题。
- 优化概览图表、大型列表、启动器搜索、网络采样和菜单栏更新，缩小 macOS 应用体积。

## 0.5.20

- On macOS 27, adjacent icons are less likely to be mistaken for icons outside the menu bar. RockshinOps waits for positions to settle, makes room by collapsing expanded groups when needed, and checks the order after each move.
- Releasing outside a section cancels the drag. If a move fails, RockshinOps tries to restore the previous layout and keeps the error visible. Icons moved into a hidden section keep the order shown in the preview.
- Search keeps the selected icon as results change. If it disappears, pressing Return no longer opens another app. Fixed missing or incorrect previews on vertically stacked displays.
- Fixed early dismissal of Control Center popovers, stale menu bar readings after changing settings and lost color changes during a save.

### 中文

- 修复了 macOS 27 上相邻图标被误判为超出菜单栏、导致拖不动的问题。移动前会等图标位置稳定，必要时先收起已展开的分区腾出空间，移动后再核对实际顺序。
- 在分区外松手会取消拖动。移动失败时会尝试恢复原布局，错误提示不会再被后台刷新清掉。移入隐藏分区的图标顺序与预览一致。
- 搜索结果刷新后仍选中原来的图标。若图标消失，按回车不会误开其他应用。修复了显示器上下排列时预览缺失或截错屏幕的问题。
- 修复了控制中心弹窗提前收起、更改设置后菜单栏仍显示旧读数，以及连续选色时最后一次修改未保存的问题。

## 0.5.19

- On a Mac running on battery, open the menu bar battery panel to switch Low Power Mode on or off. The meter turns yellow when the mode is active and follows changes made in macOS.
- The switch changes only the battery setting. Plugging in keeps your power adapter setting and brings back **Top up** if charging controls are enabled. Turning Low Power Mode off restores the previous battery mode when known, or Automatic otherwise.
- You can use the switch with charging controls off. If prompted, choose **Enable helper**, approve it in System Settings, then click the switch again.

### 中文

- Mac 使用电池供电时，打开菜单栏电池面板就能切换「低电量模式」。开启后电量条变黄，在 macOS 中调整也会同步到面板。
- 开关只调整电池供电时的设置，接电后的电源模式保持不变。已启用充电管理时，接电后原位置会显示「充满」。关闭低电量模式时会恢复之前的电池模式，没有记录时恢复「自动」。
- 未开启充电管理也能使用省电开关。如果出现授权提示，点「启用助手」，在系统设置中批准后再点一次开关。

## 0.5.18

- With file search enabled, Launcher now picks up new downloads, extracted files, moves and renames in the background. Open searches update automatically and keep the selected result when it is still available.
- Fixed missed downloads at startup and after interrupted file watching. On macOS, Launcher also detects newly available iCloud Drive folders and, when enabled for this session, new WeChat download folders.
- Reduced memory allocations during repeated renames. File changes no longer send refresh notifications to the clipboard view.

### 中文

- 启用文件搜索后，启动器会在后台更新新下载、解压、移动或改名的文件。已打开的搜索结果自动刷新，原先选中的项目仍在列表中时会保持选中。
- 修复启动期间和监听中断后漏收新文件的问题。macOS 版能识别稍后挂载的 iCloud 云盘，也能在本次运行已开启微信文件搜索时识别新账号的接收目录。
- 减少连续改名时的内存分配。切换到剪贴板后，文件变化不再向面板发送刷新通知。

## 0.5.17

- Energy is the home for charging controls. Settings shows the current charging status and opens the power management section.
- Battery menu bar display and battery alerts are grouped in Settings. The high-energy app list sits next to its threshold.

### 中文

- 在能耗页面统一管理充电。设置中显示当前充电管理状态，并可跳转到电源管理。
- 菜单栏电池显示和电池提醒统一放在设置中。高功耗应用列表与筛选阈值放在一起。

## 0.5.16

- Charging controls remember the selected charge limit and reapply it when RockshinOps starts, including after a Mac restart, when the system policy is unchanged. Normal Quit restores the previous system limit until the app starts again.
- Restoring the original limit, disabling charging controls or changing the system policy clears the saved target. Automatic restoration of custom limits requires an approved helper.

### 中文

- 充电管理会记住设定的上限，在系统充电策略未变化时，于 RockshinOps 下次启动时重新应用，包括 Mac 重启后。正常退出时恢复之前的系统上限。
- 点击「恢复原值」、关闭充电管理或修改系统充电策略，会清除保存的目标。自动恢复自定义上限需要已获批准的限充助手。

## 0.5.15

- The Launcher prepares its search window in the background when its shortcut is enabled, opens and closes without the macOS window animation, and immediately restores the search field and selection on reopen.
- On macOS, opening a file or folder now dismisses the Launcher before handing it to the system. A failed open restores the panel, while an older request cannot interrupt a newer invocation.
- Keyboard actions wait for refreshed search results and avoid opening an item that replaced the selected result.

### 中文

- 启用启动器快捷键后，后台提前准备搜索窗口。macOS 上取消窗口出现和消失动画，重新打开时立即恢复搜索框和选中状态。
- macOS 打开文件或文件夹时先收起启动器，再交给系统处理。打开失败会恢复窗口，旧请求不会打断新一次唤起。
- 键盘操作会等待最新搜索结果确认，避免误打开替换原选中项的新结果。

## 0.5.14

- The macOS native and color battery styles now place the plug or lightning bolt in the center of the battery. The menu bar keeps a consistent width when power changes.

### 中文

- 「macOS 原生」和「macOS 彩色」电池图标将插头和闪电放回电池中央，接电状态变化时保持菜单栏宽度不变。

## 0.5.13

- The macOS menu bar now refreshes when the power source changes. The plug and lightning bolt sit beside the battery gauge. The color style uses green for charging, blue for plugged in without charging, and a monochrome fill on battery power. Low battery and Low Power Mode colors still take priority when applicable.
- On supported Apple silicon Macs, RockshinOps reads live AppleSMC current and power to keep the charging indicator and power flow in sync when macOS battery readings lag.
- Energy and the battery panel now show when the Mac is waiting to resume charging and when Optimized Battery Charging pauses below your manual limit. Your macOS charging settings stay unchanged.

### 中文

- 修复插拔电源后菜单栏电池图标更新慢、插头和闪电遮挡电量的问题。「macOS 彩色」在充电时显示绿色，接电未充时显示蓝色，使用电池时显示黑白色，保留低电量和低电量模式的颜色提示。
- 支持的 Apple 芯片 Mac 直接读取 AppleSMC 的实时电流和功率，减少系统电池读数滞后导致的充电标识和功率流向误报。
- 「能耗」和电池浮窗会提示正在等待系统恢复充电。若「优化电池充电」提前暂停充电，会同时显示暂停电量和手动上限，保留原有 macOS 充电设置。

## 0.5.12

- RockshinOps now checks whether an approved charge helper actually responds. If the connection fails, choose **Repair helper** in Energy or the battery panel. RockshinOps checks again before replacing the registration. macOS may ask for approval again.
- On macOS 27, if the helper is unreachable, enter a custom limit and choose **Authorize … once**. The system prompt applies only to that change. Background sampling and Quit never request administrator authorization. Older Macs using AppleSMC still require a working helper.

### 中文

- 修复限充助手已获批准但无法启动时仍显示可用的问题。可在「能耗」或电池弹窗点击「修复助手」。应用会先复查连接，仍无法连接时才重新注册。macOS 可能要求再次批准。
- 在 macOS 27 上，助手无法连接时，输入自定义上限后可选择「单次授权」。系统授权仅用于本次更改，后台采样和退出时不会弹出授权请求。通过 AppleSMC 限充的旧款 Mac 仍需可用的助手。

## 0.5.11

- Charging controls now default to off and can be enabled from Settings → General or Energy → Power management. Both switches stay in sync. Turning them off restores the original charge policy when RockshinOps owns it. Battery monitoring remains available.
- Existing charge sessions carried across in-app updates remain enabled to preserve their original policy.
- Added AppleSMC charge-limit fallback for older macOS versions without system charge limits, with verified helper writes and restoration on normal Quit.
- Fixed a Windows path handling issue in frontend validation that blocked the v0.5.10 release.

### 中文

- 充电管理默认关闭，可在「设置 → 通用」或「能耗 → 电源管理」开启，两处状态同步。关闭时恢复 RockshinOps 接管前的充电策略，电池监测仍可使用。
- 应用内更新时已有的限充会话保持开启，以便恢复原充电策略。
- 为没有系统充电上限的旧版 macOS 增加 AppleSMC 限充支持，助手写入后会校验，正常退出时恢复原策略。
- 修复前端检查对 Windows 路径的处理，解决 v0.5.10 发布受阻的问题。

## 0.5.10

- Added AppleSMC charge-limit fallback for older macOS releases without system charge limits (such as macOS 15 Sequoia and macOS 26.0–26.3). RockshinOps probes hardware firmware limits (`bfF0`/`bfD0`/`bfE0`, e.g. macOS 15.8+) first and falls back to the SMC charging switch (`CHTE` or `CH0B`/`CH0C`) with 2% hysteresis while running and automatic restoration on normal Quit.
- Extended the on-demand charge helper XPC protocol to validate and verify SMC writes with readback and rollback, and updated the battery UI to guide helper approval and explain hardware-mode behavior.

### 中文

- 兼容没有系统充电上限的旧版 macOS（如 macOS 15 Sequoia、macOS 26.0–26.3）：运行时自动探测 AppleSMC，优先使用硬件固件限充（`bfF0`/`bfD0`/`bfE0`，如 macOS 15.8+），否则回退到 SMC 充电开关（`CHTE` 或 `CH0B`/`CH0C`，运行期间以 2% 回差维持，正常退出时自动恢复允许充电）。
- 扩展按需启动的限充助手 XPC 协议以支持 SMC 校验写入、回读核验与失败回滚，并更新电池界面引导批准助手和说明硬件限充行为。

## 0.5.9

- The macOS battery panel and Energy page now hide paths that round to 0.00 W. When the adapter powers only the Mac, the diagram shows a single path. If all paths read zero, the diagram disappears.
- Refined the power plug, battery and laptop icons to make the power flow easier to read.

### 中文

- macOS 电池浮窗和能耗页自动收起显示为 0.00 W 的支路。电源只给 Mac 供电时，功率图只显示一条路径。所有支路都为零时，整张功率图自动隐藏。
- 更新电源插头、电池和电脑图标，让供电方向更容易辨认。

## 0.5.8

- See how power flows between the adapter, battery and Mac in the menu bar panel and Energy. Animated paths change width with measured wattage and respect Reduce Motion.
- See which apps use significant energy over the last 30 seconds. Choose a Low, Medium or High threshold in Energy → Power management. On supported Macs, this uses macOS energy impact and excludes background services.

### 中文

- 菜单栏电池浮窗和能耗页新增动态功率图。连接电源时可查看适配器、电池与 Mac 之间的供电方向，路径粗细随实测功率变化，并支持「减少动态效果」。
- 支持的 Mac 可根据系统最近 30 秒的能耗影响列出高功耗应用和图标，过滤后台服务。在「能耗 → 电源管理」可选择低、中、高三档阈值，默认中档。

## 0.5.7

- Select the macOS update package for the Mac's hardware architecture, including Intel builds running under Rosetta on Apple silicon.
- Verify that macOS release packages contain the expected executable architecture.

### 中文

- macOS 更新根据硬件架构选择安装包，包括通过 Rosetta 运行的 Intel 版本。
- 增加 macOS 发布包可执行文件的架构校验。

## 0.5.6

- Improve temporary menu bar icon placement on macOS 27 and preserve the hidden panel layout.
- Fix stale icon frame cropping and refine visible and hidden icon previews.

### 中文

- 改进 macOS 27 菜单栏图标临时显示的位置，保持隐藏栏布局稳定。
- 修复旧图标坐标导致的裁切问题，调整可见区与隐藏区的图标预览。

## 0.5.5

- Preserve charge limits and temporary top-up state across built-in updates and deferred restarts, while respecting external changes.
- Improve menu bar overflow icon sizing and temporary reveal behavior.

### 中文

- 应用内更新及延后重启时保留充电上限和临时充满状态，同时尊重外部修改。
- 改进菜单栏展开栏图标大小和临时显示行为。

## 0.5.4

- Improve menu bar layout and overflow previews with consistent 24-point icons and original application artwork where available.
- Fix overflow panel hover highlights when icons or status readings refresh.

### 中文

- 改进菜单栏布局和展开栏预览，统一使用 24 点图标，并在可用时显示应用原始图标。
- 修复图标或状态读数刷新时展开栏悬停高亮异常。

## 0.5.3

- Allow the menu bar expand arrow to be reordered within the visible section while keeping it available for expanding hidden items.
- Reject attempts to move the arrow into hidden sections on supported macOS versions.

### 中文

- 支持在菜单栏可见区调整展开箭头的位置，并保持展开隐藏图标的入口可用。
- 在受支持的 macOS 版本上阻止将展开箭头移入隐藏分区。

## 0.5.2

- Improve macOS menu bar icon discovery, separate battery and disk controls, preview sizing, and recovery of hidden items after restart.
- Keep the expand control available and preserve the previous layout when the system rejects a hiding request.
- Check the current icon before opening its menu, keep temporary icons visible while their popover is open, refresh dynamic previews, and restrict the blank-space context menu.

### 中文

- 改进 macOS 菜单栏图标识别，支持独立调整电池和磁盘图标，修复预览大小和重启后的隐藏图标恢复。
- 保持展开按钮可用，并在系统拒绝隐藏请求时保留原有布局。
- 打开菜单前检查当前图标，弹窗打开期间保持图标可见，更新动态预览，并修复空白处右键菜单误触。

## 0.5.1

- Give RockshinOps battery and disk items independent menu bar visibility controls on macOS 27 and keep the expand button available.
- Filter duplicate accessibility representations and stale Input Sources host entries in the overflow panel. Saved panel order remains independent of the macOS 27 physical menu bar order.
- Use an independently registered, certificate-scoped charge helper for new approvals while reusing an existing enabled helper. Fix registration failures when upgrading from a differently signed local build.

### 中文

- macOS 27 支持独立调整电池和磁盘图标的可见性，保留菜单栏展开按钮。
- 过滤重复辅助功能图标及输入法宿主残留项。macOS 27 弹窗排列可独立保存。
- 新授权使用按签名证书独立登记的限充助手，已启用的助手继续复用，修复从不同证书签名的本地版升级后助手无法注册的问题。

## 0.5.0

- Add macOS battery menu controls with customizable charge limits, temporary charge to full, power flow and high CPU activity. The Energy page shares the same controls and stays in sync with the menu panel.
- Add an on-demand charge helper for supported Apple silicon Macs. Custom limits on macOS 27 use private system interfaces and require one-time helper approval. Charging can take time to stop after setting a limit.
- Add six battery menu bar styles, optional percentage and low power color, plus charge and battery heat alerts.
- Improve macOS 27 menu bar item recovery and tray visibility.

### 中文

- 新增 macOS 菜单栏电池控制，支持自定义充电上限、临时充满、充放电功率和高 CPU 占用进程。能耗页与弹窗共用控件并同步状态。
- 支持的 Apple 芯片 Mac 可启用按需运行的限充助手。macOS 27 自定义上限使用系统私有接口，首次使用需批准助手。设置上限后电池停充可能存在延迟。
- 新增六种菜单栏电池样式、百分比及低电量模式颜色选项，以及充电和电池高温提醒。
- 改进 macOS 27 菜单栏项目恢复和托盘显示。

## 0.4.9

- Normalize macOS 27 `MenuBarAgent` menu bar captures and fallback icons to the active menu bar height, clamp capture rectangles to the menu bar bounds, and keep captures on the matching menu bar window.
- Restore the original filled template arrow for the menu bar toggle button and preserve light/dark menu bar appearance for layout strips and fallback icons.

### 中文

- 将 macOS 27 `MenuBarAgent` 菜单栏截图与回退图标统一适配到当前菜单栏高度，裁剪矩形限制在菜单栏范围内，并按菜单栏窗口位置匹配截图来源。
- 恢复菜单栏切换按钮原有的实心模板箭头，布局条与回退图标继续跟随浅色／深色菜单栏外观。

## 0.4.8

- Strip the opaque frosted menu bar backdrop from macOS 27 layer-24 `MenuBarAgent` captures, adapt the menu bar layout strip and fallback icons to light and dark menu bars, and replace the menu bar toggle icon with native SF Symbol chevrons (`chevron.left` / `chevron.right`).
- Filter macOS 27's built-in overflow indicator (`«`) and avoid capturing overflowed apps as repeated chevrons, using 2x Retina app icons / SF Symbols until space frees up and automatically recapturing after hiding or expanding.
- Exclude RockshinOps' own toggle button from the visible menu bar item list, match camelCase system item identifiers such as `screenMirroring` and `primaryBentoBox`, and keep `Spotlight` on the visibility allowlist.

### 中文

- 去除 macOS 27 layer-24 `MenuBarAgent` 菜单栏截图自带的不透明灰底方块，使布局条与回退图标自动适配浅色／深色系统菜单栏，并将菜单栏切换图标更换为原生 SF Symbol 箭头（`chevron.left` ／ `chevron.right`）。
- 过滤 macOS 27 原生刘海溢出按钮 `«` 并跳过折叠区错误裁剪，溢出期间显示 2x Retina 应用图标／SF Symbol，隐藏或展开腾出空间后自动补采真实菜单栏图标。
- 从「可见」列表中排除 RockshinOps 自身切换按钮，大小写不敏感匹配驼峰系统项标识（如 `screenMirroring`、`primaryBentoBox`），并将 `Spotlight` 纳入白名单防止误隐藏。

## 0.4.7

- Support macOS 15–27 in a single package: pin the minimum macOS deployment target to 15.0 and dispatch the menu bar manager backend by OS version at runtime.
- Add an Accessibility (`AXExtrasMenuBar`) owner-attribution fallback for macOS 26 when Control Center reports placeholder names for third-party menu bar items.
- Add a macOS 27 `MenuBarAgent` menu bar backend using Accessibility discovery, dynamically loaded `MenuBarClientCore` allowlist hiding with explicit rejection errors, layer-24 icon cropping, and app icon / SF Symbol fallbacks.

### 中文

- 单安装包兼容 macOS 15–27：显式固定最低部署版本为 macOS 15.0，并在运行时按系统版本分流菜单栏管理后端。
- 为 macOS 26 增加辅助功能（`AXExtrasMenuBar`）归属回退，恢复被控制中心报告为占位名的第三方菜单栏图标归属。
- 为 macOS 27 新增 `MenuBarAgent` 菜单栏后端，支持通过辅助功能发现图标、按需动态加载 `MenuBarClientCore` 执行隐藏并在被拒时显式报错、layer-24 图标裁剪以及应用图标／SF Symbol 回退。

## 0.4.6

- Improve macOS menu bar hover responsiveness: remove the implicit fade transition on the overflow panel backdrop, pause background tray, clipboard and Keep Awake updates while menus are tracking, and limit motion monitoring to active hover or panel states.
- Reduce background CPU and memory use across macOS sampling, connection parsing, Launcher indexing, space and uninstall scans, clipboard search, and live dashboard and chart updates.

### 中文

- 改进 macOS 菜单栏悬停响应：移除展开面板背景的隐式淡入过渡，菜单跟踪期间暂停后台托盘、剪贴板和保持唤醒刷新，并将鼠标与滚轮监听限制在悬停或面板打开状态。
- 降低 macOS 采样、连接解析、启动器索引、磁盘与卸载扫描、剪贴板搜索以及实时面板和图表更新的后台 CPU 与内存占用。

## 0.4.5

- Replace the framework update window with app-owned native update alerts, a cancellable progress window, release notes, skip/remind choices and optional automatic downloads.
- Offer to relaunch immediately after an automatic or manual update is installed.
- Fix macOS menu bar hover during timed Keep Awake sessions: tray and countdown text updates are deferred while a native menu is open, avoiding repeated menu rebuilds and high CPU use.

### 中文

- 更新提示改用应用自持的原生对话框，提供可取消的进度窗口、更新说明、跳过/稍后提醒和可选自动下载。
- 手动或自动安装更新后，可直接选择立即重新启动。
- 修复 macOS 定时保持唤醒期间悬停菜单栏的问题：原生菜单打开时暂缓托盘和倒计时文本刷新，避免反复重建菜单导致 CPU 占用升高。

## 0.4.4

- Reduce background CPU and memory usage across system sampling, connection parsing, Launcher indexing and live dashboard updates.
- Speed up Launcher file search with a precomputed pinyin table and lower-overhead clipboard history and app-uninstall scans.
- Trim startup work and package size by removing unused dependencies and assets.

### 中文

- 降低系统采样、连接解析、启动器索引和实时面板更新的后台 CPU 与内存占用。
- 启动器文件搜索改用预生成拼音表，剪贴板历史与应用卸载扫描开销更低。
- 移除未使用的依赖与资源，减少启动开销与包体积。

## 0.4.3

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

## 0.4.2

- Fix macOS menu bar management failing to apply settings when native responses contain incorrectly encoded boolean values.

### 中文

- 修复 macOS 菜单栏管理因原生响应中的布尔值编码错误而无法应用设置的问题。

## 0.4.1

- Improve macOS menu bar overflow responsiveness and restore the panel after a temporary item-list failure.
- Fix rapid reopening, temporary icon return, drag placement, settings recovery and shortcut recording.

### 中文

- 改善 macOS 菜单栏展开速度，图标列表暂时读取失败后自动恢复。
- 修复快速重新打开、临时图标归位、拖动位置、设置恢复和快捷键录制问题。

## 0.4.0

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

## 0.3.16

- Keep macOS login launches in the menu bar without a window or Dock icon until the app is opened.
- Add live peak tracking and easier chart inspection, show available CPU and GPU temperatures, and reduce chart rendering work.
- Refine navigation icons and desktop reading sizes.

### 中文

- macOS 登录启动时仅驻留菜单栏，打开应用后才显示窗口和 Dock 图标。
- 增加趋势图实时峰值追踪，改善图表查看，显示可用的 CPU 和 GPU 温度，并减少图表渲染开销。
- 调整导航图标和桌面指标读数字号。

## 0.3.15

- Use one type scale across the desktop app so page titles, card labels and live readings are easier to scan.
- Improve contrast in the sidebar, tables, chart labels and Launcher. Keep process IDs readable and wide tables horizontally scrollable in narrow windows.

### 中文

- 统一桌面应用字号，让页面标题、卡片标签和实时读数更易扫读。
- 提高侧栏、表格、图表标签和启动器的文字对比度。进程表完整显示 PID，窄窗口下可横向滚动查看宽表格。

## 0.3.14

- Open the Launcher shortcut above Launchpad on macOS Sequoia.
- Refresh the hardware detail and Sensors views, with clearer readings and trend charts that show recorded values and timestamps on hover.

### 中文

- 在 macOS Sequoia 打开启动台时，仍可通过全局快捷键唤出 RockshinOps 启动器。
- 更新硬件详情和传感器页面，改善读数布局，悬停趋势图可查看采样值和时间。

## 0.3.13

- Fix stale macOS menu bar items after apps recreate their icons, and verify the target item and its position when moving it.
- Keep the Dock and window navigation consistent when hiding and reopening the main window.
- Read available Mac hardware identity without waiting for an unrelated Activation Lock query.

### 中文

- 修复 macOS 应用重建菜单栏图标后，旧图标仍显示或提示已退出的问题，移动时核对目标和位置。
- 修复主窗口隐藏、重新打开时的 Dock 图标和页面跳转问题。
- 改善 Mac 硬件信息读取，避免等待无关的激活锁查询。

## 0.3.12

- Reduce macOS monitoring overhead while the main window is hidden and keep menu bar metrics and history up to date.
- Speed up Launcher file indexing and search, Space scans, and native process and sensor sampling. Load less JavaScript at startup.
- On macOS, reduce idle clipboard polling work and choose any Keep Awake duration directly from its first submenu.

### 中文

- 降低 macOS 主窗口隐藏时的监控开销，菜单栏指标和历史记录仍持续更新。
- 加快启动器文件索引与搜索、空间扫描、原生进程与传感器采样，减少启动时加载的 JavaScript。
- 减少 macOS 剪贴板空闲轮询开销。保持唤醒的所有时长均可从一级子菜单直接选择。

## 0.3.11

- Continue the public macOS signing test with an in-app update from v0.3.10 under the same project signing identity.

### 中文

- 继续公开版 macOS 签名测试。使用与 v0.3.10 相同的项目签名身份，供用户从 App 内升级验证。

## 0.3.10

- Start public macOS signing tests. GitHub installers and in-app updates share one project signing identity.
- Moving from an older ad-hoc build can require granting Accessibility and Screen Recording again. Quit and reopen after enabling Screen Recording.

### 中文

- 开始公开版 macOS 签名测试。GitHub 安装包和 App 内更新包使用同一项目签名身份。
- 从旧临时签名版升级时，可能需要重新授予辅助功能和屏幕录制权限。开启屏幕录制后请退出并重新打开 App。

## 0.3.9

- Follow-up release for testing update detection and installation with the local macOS signing workflow.

### 中文

- 用于验证本机签名版查询新版本和覆盖升级的后续发行版。

## 0.3.8

- Make status icon previews slightly smaller across all Menu Bar layout sections while keeping the minimum hit area.
- Restore manual update checks for locally signed macOS builds. New versions are installed through the local signing workflow.

### 中文

- 略微缩小菜单栏管理「布局」各分区的图标预览，保留最小操作区域。
- 本机签名版恢复手动检查更新。安装新版时仍使用本机签名升级流程。

## 0.3.7

- Add a macOS workflow to build, install and upgrade RockshinOps with a pinned local signing certificate. The local upgrade command verifies the release archive and the app's signing identity before replacement.
- Explain when to quit and reopen RockshinOps after enabling Screen Recording for menu-bar previews.

### 中文

- macOS 支持用固定本机证书打包、安装和升级。升级命令验证发布包和应用签名身份后才覆盖已安装版本。
- 菜单栏管理会提示首次开启屏幕录制后退出并重新打开 RockshinOps。

## 0.3.6

- Refine typography and spacing across monitoring cards. At narrower window widths, detail cards use one column, crowded statistics stack, and the last overview card fills the row when it sits alone.
- Keep dot-history charts evenly spaced as cards resize. Add subtle page and chart transitions that follow the system Reduce Motion setting.

### 中文

- 调整监控卡片的字号和间距。窗口较窄时，详情卡片改为单列，空间不足的统计项纵向排列，概览最后一张单独成行的卡片铺满整行。
- 点阵历史图随卡片等比缩放，保持点距均匀。页面和图表动效遵循系统的「减少动态效果」设置。

## 0.3.5

- Add Quick Cleanup for older caches, logs and temporary files. Search and review selected items before moving them to the system Trash. Downloads and Xcode build caches require manual selection.
- Review a paged list before emptying the Trash. Permanent deletion checks file contents after staging, preserves changed items and Linux restore metadata, and reports incomplete operations with recovery paths when available.
- Show per-item disk usage and account for shared hard links in the estimated space to free. Canceling releases the review.
- Keep tray updates in order during preference changes and limit input-source transitions to entering and leaving Calculator.

### 中文

- 新增「快速清理」，可筛选和复核较旧的缓存、日志与临时文件，再移入系统废纸篓。下载文件和 Xcode 构建缓存需手动选中。
- 清空废纸篓前可分页复核。永久删除在暂存后核对文件内容，保留发生变化的条目和 Linux 恢复信息，并报告部分失败和可用的恢复路径。
- 清单显示每项磁盘占用，预计释放空间按共享硬链接去重。取消时释放本次复核。
- 设置变更期间保持菜单栏更新顺序，只在进入或离开计算器时切换输入源。

## 0.3.4

- On macOS, Launcher places matching apps from `/Applications` and `~/Applications` first and ranks those apps by name match.

### 中文

- macOS 启动器优先显示 `/Applications` 和 `~/Applications` 里的匹配应用，组内按名称匹配度排序。

## 0.3.3

- Clipboard history preserves existing items if a write fails, reports when pinned items fill the budget, and keeps copy order after a system clock change. Search results and preview focus stay in sync with the current view.
- Launcher refreshes early app searches, keeps excluded files out, and handles overlapping folders, replaced paths and held shortcuts correctly.
- Calculator keeps continuation input while saving and through a retry. Canceling a calculation discards its queued input, and deletion preserves row references.
- Space analysis scans the volume containing the home directory, preserves Trash accounting, and keeps the latest folder or tab selection.
- Live metrics keep updating across system clock and language changes. Keep Awake uses elapsed time for timed sessions, and Linux keeps a readable battery result when another power supply disappears.

### 中文

- 剪贴板写入失败时保留旧记录，置顶占满容量时显示提示。系统时间回拨后仍按复制顺序排列，搜索结果和预览焦点随当前视图更新。
- 启动器修复了首次应用搜索、排除目录、重叠索引、路径替换以及长按快捷键的问题。
- 计算器在保存和失败重试期间保留后续输入。取消算式时清除对应的待续输入，删除操作保留行引用的指向。
- 空间分析按主目录所在卷扫描，保持废纸篓容量统计正确，并保留最新的目录或标签页选择。
- 切换语言或调整系统时间后，实时监控继续更新。保持唤醒按实际经过的时长计时。Linux 上其他供电设备消失时，仍会显示可用的电池读数。

## 0.3.2

- On macOS, each Clipboard history item and saved snippet appears in a separate full-width card.
- Fit tall and wide clipboard thumbnails inside a square without distorting the image or overlapping nearby cards.

### 中文

- macOS 剪贴板历史和片段的每条记录均显示为独立的全宽卡片。
- 修复剪贴板缩略图越界。长图和宽图会在方框内等比缩放，避免盖住相邻记录。

## 0.3.1

- On macOS, Keep Awake shows a live countdown and local end time. Choose 30 minutes, 1–12 hours, 24 hours, or an indefinite session. Extend a timed session by 15 minutes or keep the display awake for the current session.
- Upgrade the desktop framework to MyGo 0.10.0.

### 中文

- macOS 保持唤醒显示逐秒倒计时和本地结束时间。可选 30 分钟、1 至 12 小时、24 小时或无限期。定时会话可续时 15 分钟，也可为当前会话打开「保持屏幕亮起」。
- 将桌面框架升级到 MyGo 0.10.0。

## 0.3.0

- On macOS, record and search local clipboard history for text and images. Pin records, save text as reusable snippets, and access history from the sidebar, menu bar, or Launcher with `⌘4`.
- Add timed Keep Awake to the macOS menu bar and sidebar visibility settings for Calculator and Clipboard.
- Improve Launcher app activation, thumbnail reuse and keyboard navigation. Refine Calculator wrapping, leading-zero handling and layout.
- Upgrade to MyGo 0.9.0 and calculate total CPU usage directly from busy ticks.

### 中文

- macOS 新增本地剪贴板历史，可搜索文本和图片、置顶记录、将文本另存为片段，并从侧栏、菜单栏或启动器 `⌘4` 打开历史。
- macOS 菜单栏新增定时保持唤醒。设置中可显示或隐藏侧栏的计算器和剪贴板入口。
- 优化启动器打开应用、缩略图复用和键盘切换，改进计算器长算式换行、前导零和布局。
- 升级 MyGo 0.9.0，并直接使用忙碌计数计算总 CPU 使用率。

## 0.2.18

- Use a damped spring for the Launcher highlight as the pointer moves across results. Keyboard selection and Reduce Motion place the highlight immediately.
- Reuse matching result rows on reopen, and reuse filename scores for duplicate names in file search.

### 中文

- 鼠标划过启动器结果时，高亮使用阻尼弹簧连续滑动。键盘选择和「减少动态效果」时直接定位。
- 重开启动器时复用匹配的结果行，文件搜索复用同名文件的名称评分。

## 0.2.17

- Align the Calculator title, description and settings button on one line.

### 中文

- 将计算器标题、说明和设置按钮对齐在同一行。

## 0.2.16

- Soften the Launcher window shadow.

### 中文

- 柔化启动器窗口的阴影。

## 0.2.15

- On macOS, temporarily use an enabled Apple English keyboard layout in Calculator and restore the previous input source on exit, while respecting manual changes.
- Display Chinese grouping units consistently in expressions, answers and references.

### 中文

- macOS 计算器临时使用已启用的 Apple 英文键盘布局，离开时恢复原输入法，并尊重手动切换。
- 统一算式、答案和引用中中文数字分组单位的显示。

## 0.2.14

- Add Calculator with editable calculation history, linked answers, grouping and precision settings shared with Launcher.
- Evaluate expressions in Launcher, copy answers or open them in Calculator.
- Revalidate listener ownership and process identity before closing a developer port.

### 中文

- 新增计算器，支持编辑历史、引用结果，以及与启动器共享的数字分组和精度设置。
- 在启动器中计算表达式、复制结果或打开计算器。
- 关闭开发者端口前重新验证监听和进程身份。

## 0.2.12

- Add a dedicated macOS Sensors page with CPU, GPU, SSD and battery temperature trends, color-coded readings and fan speeds. Keep battery, power and sleep information on Energy.
- Add a macOS Devices page for Wi-Fi information and requested scans, paired Bluetooth connections and available battery readings, audio output selection and volume.
- Preserve in-progress volume edits when an earlier audio request completes.
- Shorten English navigation labels to Space, MenuBar and About, and place Launcher before About.

### 中文

- 新增独立的 macOS 传感器页，展示 CPU、GPU、SSD 和电池温度趋势、分段颜色及风扇转速；能耗页保留电池、功耗和睡眠信息。
- 新增 macOS 设备连接页，查看 Wi-Fi 信息并按需扫描、连接已配对蓝牙设备及查看可用电量、选择声音输出和调节音量。
- 连续调节音量时，保留尚未提交的新值，避免被旧请求响应覆盖。
- 英文导航名称缩短为 Space、MenuBar、About，启动器移到关于本机之前。

## 0.2.11

- Keep other apps' private directories out of startup file indexing. On macOS, WeChat received files can be included for the current session only.
- Reduce launcher indexing allocations and retained memory, create its search window on first use, and load settings forms on demand.

### 中文

- 启动文件索引默认跳过其他应用的私有目录；macOS 微信接收文件可按需在本次运行中加入搜索。
- 减少启动器索引的内存分配和常驻占用，首次使用时创建搜索窗口，并按需加载设置页面。

## 0.2.10

- Clarify when menu-bar management is off, show how to enable it, and disable dependent controls until it is turned on.
- Clear the selected menu-bar item when management is switched off.

### 中文

- 菜单栏管理关闭时显示状态和启用说明，并禁用相关控件。
- 关闭菜单栏管理时清除已选图标。

## 0.2.9

- Fix application Quit when the Launcher panel has been opened.
- Fix duplicate menu-bar items on secondary displays and restore previews for hidden macOS menu-bar icons. Deliver captured images as they become available.

### 中文

- 修复打开启动器面板后应用无法退出的问题。
- 修复多显示器下菜单栏项目重复和隐藏图标预览缺失，并在图像采集完成时逐项显示。

## 0.2.8

- Add a global-shortcut launcher for apps and indexed files, including pinyin matching, reveal and copy-path actions, and a dedicated settings page.
- Show available macOS chip temperatures, SMC power and fan readings, thermal pressure and active power assertions on the Energy page.
- Fix shortcut recording focus in the macOS WebView.

### 中文

- 新增全局快捷键启动器，可搜索应用及索引文件，支持拼音匹配、显示位置和复制路径，并提供独立设置页。
- 能耗页展示可用的 macOS 芯片温度、SMC 功率与风扇转速、热压力及电源断言。
- 修复 macOS 窗口中快捷键录制无法获取焦点的问题。

## 0.2.7

- Rebuild space analysis around a single allocated-size scan with folder browsing, largest files, cleanup suggestions and reviewed trash actions.
- Add a developer ports panel with listener search, favorites, address copying and process details.
- Add an OS-backed Open at login setting for packaged builds.
- Redesign the bilingual website and select downloads for the visitor's platform.

### 中文

- 重做空间分析，通过一次扫描查看文件夹占用、大文件及清理建议，并在核对后移入废纸篓。
- 新增开发者端口面板，支持搜索监听端口、收藏、复制地址和查看进程详情。
- 正式版新增系统开机启动设置。
- 改版双语官网，按访问平台选择下载包。

## 0.2.5

- Unify app, executable, installer and configuration names as RockshinOps; preserve existing settings during the transition. Older LocalOps installations require one manual installation.
- Improve page switching, idle preloading, retained tables, incremental history, native collection concurrency and cached rendering.
- Add macOS per-connection transfer rates, byte counters and TCP RTT, including long-latency parsing fixes and isolation of unmatched QUIC flows.
- Refine menu-bar selection and pointer dragging with live reordering, settling animations and failure rollback; retain successful icon previews.
- Remove reload and developer-tool actions from the production View menu; improve macOS resize pacing and About-page refreshes.
- Publish bilingual website metadata, structured data, sitemap and Agent-readable Markdown/llms.txt.
- macOS builds remain ad-hoc signed: installing an updated build can require removing and re-adding stale Accessibility or Screen Recording permissions.

### 中文

- App、可执行文件、安装包和配置统一为 RockshinOps，保留旧设置；旧 LocalOps 安装需要手动安装一次。
- 优化切页、空闲预加载、列表复用、增量历史、原生并行采集和渲染缓存。
- 新增 macOS 连接流量、速率及 TCP RTT，并修复大延迟数值解析及 QUIC 记录导致其他连接指标丢失的问题。
- 优化菜单栏选中态和拖动动画，支持实时让位与失败回退，保留已捕获的图标。
- 正式版本移除刷新和开发者工具入口，优化窗口缩放与关于本机刷新。
- 发布双语官网 SEO、结构化数据、站点地图和 Agent 可读内容。
- macOS 仍采用临时签名；覆盖安装后可能需要移除并重新添加辅助功能或屏幕录制授权。

## 0.2.4

- Refresh RockshinOps branding, navigation, settings and hardware views, with smoother macOS resizing.
- Rebuild Processes and Connections with compact tables, sorting, search, pause/resume and real process history charts.
- Add confirmed Quit and Force Quit with process identity and OS permission checks. Windows supports Force Quit only.
- Add macOS menu-bar icon sections, previews, reordering, temporary reveal and appearance controls.
- Save settings automatically and optionally hide the Dock icon when closing the main window.
- Keep LocalOps installer and executable names for compatibility with existing signed updates and relaunch paths.

### 中文

- 更新 RockshinOps 品牌、导航、设置和硬件页面，优化 macOS 窗口缩放。
- 重做进程与连接列表，支持排序、搜索、暂停和真实进程历史图表。
- 新增确认后退出与强制退出，核对进程身份并遵循系统权限；Windows 仅支持强制退出。
- 新增 macOS 菜单栏图标分区、预览、排序、临时显示和外观设置。
- 设置自动保存，可选择关闭窗口时隐藏 Dock 图标。
- 安装包和可执行文件保留 LocalOps 名称，兼容旧版签名更新与重启路径。

## 0.2.3

- On macOS, optionally use the system proxy for update checks and downloads. PAC scripts and authenticated proxies are not supported.

### 中文

- macOS 新增更新使用系统代理的选项，适用于检查和下载更新；不支持 PAC 自动代理脚本及需要认证的代理。

## 0.2.2

- Explore disk folders and review selected files before moving them to the system trash.
- Review installed macOS apps and possible associated files before moving selected items to the trash. Search results may be incomplete and name matches may be shared.
- Show scan permission limits and provide access to macOS Full Disk Access settings.
- Continue to receive signed updates from GitHub Releases.

### 中文

- 浏览磁盘文件夹，核对所选项目后可移入系统废纸篓。
- 查看已安装的 macOS 应用及可能的关联文件，核对后将所选项目移入废纸篓。搜索可能不完整，名称匹配的文件可能由其他应用共享。
- 显示搜索权限限制，并提供前往 macOS 完全磁盘访问权限设置的入口。
- 继续通过 GitHub Releases 接收签名更新。

## 0.2.1

- Check for signed updates automatically after launch and daily while LocalOps is running.
- Check manually from Settings, the app menu or the tray menu. Read release notes, install, skip a version or choose a reminder; relaunch when ready.
- Updates are downloaded from GitHub Releases and verified with the public key embedded in the app. Automatic installation requires opting in.
- macOS and Windows installations must be writable by the current user. Linux system packages should be upgraded through the package manager.
- Existing v0.2.0 users must install v0.2.1 manually once to enable future updates. macOS notarization and Windows code-signing status are unchanged.

### 中文

- 启动后及持续运行期间每天自动检查签名更新。
- 设置、应用菜单和托盘菜单新增“检查更新”。支持查看更新说明、安装、跳过版本或稍后提醒，重启时机由你决定。
- 从 GitHub Releases 下载，并用应用内置公钥验签；默认确认后安装，自动安装需要主动勾选。
- macOS / Windows 安装目录须对当前用户可写；Linux 系统软件包请通过包管理器升级。
- v0.2.0 用户需手动安装一次 v0.2.1，此后才能使用自动更新。系统代码签名及公证状态保持不变。
