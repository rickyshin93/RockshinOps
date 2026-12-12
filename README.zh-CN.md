# RockshinOps

[官网](https://rickyshin93.github.io/RockshinOps/zh/) · [English](README.md) · [下载](https://github.com/rickyshin93/RockshinOps/releases) · [构建状态](https://github.com/rickyshin93/RockshinOps/actions/workflows/build.yml)

RockshinOps 是面向 macOS、Windows 和 Linux 的免费开源桌面系统监控工具，使用 Go、MyGo 和 TypeScript 构建：菜单栏常驻关键指标，窗口中查看系统活动、进程、运行中的 App 和磁盘空间。

实时页面复用 DOM 节点，大型进程/连接表格仅渲染可见区域，历史更新只传新增样本；耗时的进程/连接读取不会阻塞实时指标刷新，原生采集与页面渲染保持独立。详见[性能设计与测量](docs/performance.md)。

## 平台范围

| 安装包 | 架构 | 功能状态 |
| --- | --- | --- |
| macOS | Apple Silicon / arm64 | 已实现原生采集，并在 Apple Silicon 做过桌面交互验收 |
| macOS | Intel / x86_64 | 使用相同 macOS 采集实现，CI 编译并运行自动测试 |
| Windows | x86_64 / amd64 | 已实现 CPU、内存、磁盘、网络、进程与连接采集，CI 执行真实采样 |
| Linux | x86_64 / amd64 | 已实现 CPU、内存、磁盘、网络、进程与连接采集，CI 执行真实采样 |

四个目标平台的 CI 均执行真实采集冒烟测试。桌面交互已在 macOS Apple Silicon 验收；Windows/Linux 桌面交互和特定硬件遥测仍需要对应设备验证。详见[平台采集契约](docs/platforms.md)。

## 当前能力

- **设备连接**（macOS）：集中查看 Wi-Fi 信号、信道与链路速率，按需扫描附近网络，连接/断开已配对蓝牙设备，以及切换默认声音输出、调节音量。网络名称和扫描需要定位权限，蓝牙需要对应访问权限，均从页面按钮发起。HID 电量按设备地址匹配，未提供的读数保持缺失。加入 Wi-Fi 和设备开关仍在系统设置中完成；不支持软件调音量的输出会禁用滑杆。首次进入后由 Go 按 `deviceRefreshSeconds` 独立更新，详见[设备连接说明](docs/device-connectivity.md)。

- 左侧 **启动器** 集中管理全局快捷键、文件搜索和索引状态，快捷键和普通文件搜索设置会自动保存。macOS 优先显示 `/Applications` 和 `~/Applications` 下的匹配应用，组内按名称匹配度排序。启动索引包含 iCloud 云盘，默认跳过其他 App 的私有目录。手动开启 **搜索微信文件（仅本次运行）** 后才会索引收到的文件，系统可能请求访问权限；退出应用、关闭启动器或文件搜索后，此开关会关闭，下次启动不自动扫描微信。按配置的快捷键，在浮动搜索面板中查找应用和文件。在 macOS Sequoia 上，系统启动台打开时也可以用这个快捷键调出搜索面板。
  在启动器输入 `11851-64` 等算式。按回车或点击首项复制结果，按 **⌘ 回车**（其他平台用 **Ctrl+回车**）可在计算器中打开算式。
- macOS 上，RockshinOps 运行时自动记录复制的文本和 PNG、JPEG、TIFF 图片，受系统剪贴板权限约束。主窗口左侧的 **剪贴板** 显示完整历史和图片预览，也可从菜单栏的 **剪贴板历史**进入，或在启动器按 **⌘4** 查看最多九条匹配。点 **复制**或在启动器按回车可恢复原始内容，记录保留原有位置和时间。历史保存在 `~/Library/Application Support/RockshinOps/clipboard/` 并跨重启保留。默认最多 100 条去重记录、总量 256 MiB、单张图片 64 MiB，超限先淘汰最旧的未置顶记录。文本和图片可置顶，重启或清空普通历史后仍保留。点文本行的 **另存为片段**，可按自定名称独立保存。在 **片段** 视图按名称或全文搜索并复制。片段最多在本机保存 100 条。文件及标记为保密或临时的内容会跳过。 置顶的记录在清空未置顶历史时会保留。常用文本可另存为命名片段，在 **片段** 标签中查找。
- 在 macOS 的 RockshinOps 菜单栏打开 **保持唤醒**，可直接选择 30 分钟、1 至 12 小时（每小时一档）、24 小时或无限期。菜单显示逐秒倒计时（例如 `1h 30min 30s`）和本地结束时间，可点 **延长 15 分钟** 为定时会话续时，或点 **结束保持唤醒** 提前结束。屏幕默认可以熄灭，需要时可为当前会话勾选 **保持屏幕亮起**。合盖仍遵循 macOS 的睡眠规则，退出 RockshinOps 会结束会话。
- 左侧 **计算器** 的计算纸按时间显示算式和结果。点数字、运算符或引用会显示选中色块，并把光标放在离点击最近的位置。新算式按回车或 **=** 后在原行高亮答案，随后保存到历史，焦点留在答案上。每次显式提交的新算式单独占一行。启动器导入会等待当前编辑或保存完成。继续输入或点空白处才打开下一行。编辑历史算式时，本行答案和引用结果实时更新。切换行或点空白处会保存完整的修改，按 Esc 可取消。点击答案、答案右侧的同行留白或同行的等号后，按运算键即可引用，保存后直接按运算键也可继续算。Delete 删除选中的项，空算式按退格或 Delete 可删除整行，并选中上一行的答案。继续退格会先删答案，再从算式末尾接着删。上一行没有答案时直接进入算式，删掉第一行后停下。删除运算符时直接拼接剩余内容，例如 `1+2` 变成 `12`。删除等号时答案数字接入算式，例如 `1+2=3` 变成 `1+23`。删除答案则保留原算式。按回车重新计算。编辑引用数字后会转为独立数值。引用值与源答案使用同色数字。相邻行保留短曲线，点跨行引用可展开对应曲线。宽窗键盘在右下，窄窗键盘居中放在计算纸下方。右上角设置可调整计算器和启动器的数字分组、最多小数位，并可在确认后清空共享历史。
  macOS 计算器窗口获得焦点时临时使用已启用的 Apple 英文键盘布局；离开页面、切换 App、隐藏窗口或退出时恢复原输入法，手动切换输入法优先。算式、答案和引用数字中的“万／亿／兆”统一使用小字号。
- 在 **设置 → 在侧栏显示** 可分别显示或隐藏计算器和剪贴板（macOS），默认显示。隐藏后仍可通过启动器使用这两项工具，macOS 菜单栏也仍可打开剪贴板历史。
- 进程详情支持确认后「退出」（macOS/Linux 的 SIGTERM）与「强制退出」（SIGKILL；Windows 使用终止进程）。操作前核对进程身份，遵循系统权限且不提权；请求已发送不等于进程已退出。
- **设置 → 通用 → 开机自启动** 控制系统登录项。安装后的正式应用首次打开时默认开启（不含此功能的旧版本升级后同样生效）。登录自启时只显示菜单栏或系统托盘图标，不打开主窗口。macOS 上，从菜单栏或访达手动打开 RockshinOps 后，主窗口和 Dock 图标才会显示。之后关闭窗口仍遵循「关闭时隐藏程序坞图标」设置。后续启动尊重系统设置中的开关状态，开发版不会注册登录项。若 macOS 要求批准，请在系统设置 → 通用 → 登录项允许 RockshinOps 后重试。把应用从 DMG 拖入「应用程序」后，需要先打开一次才会注册登录项。
- CPU 总量与各逻辑核心、内存分类/压力/交换空间、GPU、磁盘容量与 I/O、网络接口、电池及可用的硬件功率遥测。支持的 Mac 在传感器页可查看 CPU/GPU、SSD/NAND、电池最高温度与真实采样趋势、分类温度通道、风扇当前/目标/最低/最高转速；温度数值与趋势线按可配置的温度区间分色，不再展示高级电气读数。能耗页保留电池、电源和睡眠请求。
- 可查看最近 1、5、15 分钟或 1 小时的历史。悬停在硬件趋势图上查看采样值，点击「峰值」跟踪当前范围内的最高读数。磁盘读写、网络上下行可分别定位。再次点击同一峰值或按 Esc 取消。暂停只冻结视图，后台继续采集。历史只保存在本次运行的内存中。
- 支持的 Mac 在 CPU 和 GPU 详情页显示各自已映射通道的最高温度，点击读数可进入传感器页。历史样本有温度时，图表会同时显示该时刻的使用率和温度。
- 进程和运行中 App 的搜索、排序、CPU/物理内存排行；首屏显示后空闲预加载进程与 TCP/UDP 连接快照，切页先显示缓存并后台更新；更新失败会保留上次连接列表并显示错误。macOS 可显示匹配套接字的累计接收/发送、下载/上传速率及可用的 TCP RTT，五列均支持排序；未采集到的数据保持不可用。
- **连接 → 开发端口**按端口展示 TCP 监听记录，支持数字精确匹配端口/PID、绑定范围筛选、持久收藏、复制监听地址和查看进程详情。macOS 和 Windows 关闭端口时需确认进程和端口，随后重新核对监听和进程身份。收藏标签仅筛选对应端口（如 `:3000`），直接搜索 `3000` 同时匹配端口或 PID。IPv4/IPv6 绑定分别保留，包括双栈通配地址。收藏初始为空，保存在用户配置目录、与 `preferences.json` 同级的 `ports.json`。只显示当前权限可见的监听记录；未发现不代表端口空闲，监听地址也不代表外部可达。
- **清理 → 快速清理**只扫描当前用户主目录下配置的位置。支持的平台上，超过 30 天未更新的缓存、日志和临时文件会预选。下载目录顶层 100 MB 及以上的文件和 macOS Xcode 构建缓存需手动勾选。可按类别筛选、搜索名称或路径，并核对已选数量和大小。确认后批量移入系统废纸篓，扫描后发生变化或移动失败的项目会逐项显示。
- **清理 → 空间分析**对用户主目录所在卷并行扫描一次，按实际占用计算。硬链接只计一次，跳过符号链接和其他卷，进度按已读取容量与已用容量估算，可随时停止。结果包含顶层文件夹的容量分布、可逐层打开的文件夹、最大的 50 个文件和常见清理位置，浏览无需重新扫描。主目录下至少两级的项目经确认后可移入系统废纸篓。清空配置的废纸篓前会分页展示各项目占用，预计释放空间会合并共享的硬链接。永久删除会读取普通文件内容，并在暂存后再次验证。取消确认会释放这次复核。回执会显示部分成功，并标出因故保留在私有暂存目录中的项目路径。
- macOS 可检查已安装的应用包及按标识符在主目录、Library 和系统临时及缓存目录发现的关联候选文件；上述目录及应用目录中的各级子目录均按应用名称或声明名称的文件名边界匹配，不限制深度。选中项目可移入系统废纸篓。常见位置的候选项会先显示，其余搜索继续进行，且不受磁盘透视锁阻塞。没有 Bundle ID 的应用也支持按名称搜索，等价 Unicode 编码的名称可以匹配，返回路径保留原样。搜索不设时间或数量上限，但受权限、符号链接、其他应用包和无法通过名称识别的文件影响，结果仍可能不完整，匹配结果可能属于共享数据，需逐项核对；无法读取的位置和系统错误归入可展开的覆盖范围详情，与 App 候选项目分开显示。操作前须退出应用。系统组件、其他用户、任意名称或受限位置中的残留可能遗漏。
- macOS 卸载搜索遇到权限限制时会显示授权引导。「打开完全磁盘访问权限」直接跳到系统授权页，已安装 App 列表也保留此入口。在系统设置中允许 RockshinOps（若没有则点「+」添加），退出并重新打开 RockshinOps 后再搜索；部分系统目录仍可能受限。
- 可选菜单栏指标：磁盘剩余、CPU、内存、GPU、上传/下载速度和电池。关闭窗口继续运行，显式「退出」停止。macOS 可在**设置 → 通用 → 关闭时隐藏程序坞图标**中开启：关闭窗口后隐藏 Dock 图标，重新打开时恢复，菜单栏保持运行。
- macOS **菜单栏管理**提供可见／隐藏／始终隐藏分区、原生展开栏与搜索、图标移动、外观及全局快捷键。自身箭头和监控读数也可在布局中拖动，重启后保留位置。展开栏优先在箭头下居中，内容超出屏幕边缘时向内对齐，点击其中一项只临时移出该图标，再手动点击打开菜单；**通用 → 单个图标停留时长**默认 15 秒，可设为 5–60 秒，菜单打开期间不会收回。右键箭头可打开应用、直达菜单栏或应用设置、刷新图标、搜索、操作分区及退出。启用前先退出 Ice；辅助功能用于移动和打开图标，屏幕录制仅捕获菜单栏图标窗口。应用辅助功能兼容性与多显示器验收边界见 [STATUS.md](STATUS.md)，本机 Ice 分析和实现说明见[集成说明](docs/menu-bar-management.md)。
- **中英文界面**：设置默认「跟随系统」，按系统语言偏好匹配，不支持的语言回退英文。可手动选择「中文 / English」并保存；页面、原生菜单和菜单栏同时切换，重启后保留。
- 基于 Tailwind CSS v4 的统一 macOS 风格界面，共用卡片与控件规范，清理页提供磁盘容量概览和扫描入口；使用 Lucide 图标及 macOS 原生 App 图标（其他平台使用通用可执行文件图标）。

CPU/GPU 温度通道映射支持 Intel 与 Apple M1–M4，通道不代表单个物理核心，可用性随机型变化；App 级瓦特计量尚未实现。数据口径与限制见[硬件传感器说明](docs/hardware-sensors.md)。GPU 与系统功率取决于硬件和驱动。Windows 支持已安装 NVIDIA 驱动提供的 `nvidia-smi`，Linux 支持 AMD sysfs 和 NVIDIA SMI；GPU 面板显示一张卡。Linux 显示 sysfs 中首个系统电池，Windows 显示系统汇总电池状态。

## 安装

在 [Releases](https://github.com/rickyshin93/RockshinOps/releases) 下载对应架构：

- macOS：打开 `.dmg`，拖入 Applications。当前为 ad-hoc 签名，未做 Apple 公证；如被系统拦截，参照 [Apple 官方说明](https://support.apple.com/guide/mac-help/open-a-mac-app-from-an-unknown-developer-mh40616/mac)操作。
- Windows：运行 `RockshinOps Setup … amd64.exe`，按当前用户安装，需要 WebView2。安装包未签名，Windows 可能显示发布者提示。
- Debian/Ubuntu：`sudo apt install ./rockshinops_…_amd64.deb`，由包管理器处理声明的 GTK/WebKitGTK 依赖。
- 其他 Linux 桌面：解压 `.tar.gz`，在解压目录运行 `./rockshinops`；系统需提供 GTK 3、WebKitGTK 4.1 和兼容 AppIndicator 的托盘。压缩包不包含安装脚本。

每次发布附带 `SHA256SUMS.txt`。从 v0.2.1 开始，应用启动后及持续运行期间每天检查 GitHub Releases；也可通过**设置 → 检查更新…**、应用菜单或托盘菜单手动检查。更新窗口提供说明、下载进度、签名验证和重启选择；默认确认后安装，主动勾选后才启用自动安装。

v0.2.0 用户需先手动安装一次 v0.2.1。自动更新要求安装位置可写；Linux 系统软件包通过包管理器升级。macOS 用户可在设置中开启“更新使用系统代理”，保存后生效；不支持 PAC 自动代理脚本和需要认证的代理。检查和下载需要能访问 GitHub；更新签名不改变上述操作系统签名和公证状态。

## 开发和验证

需要 **Go 1.27.3、Bun 1.4.2**；macOS 还需 Command Line Tools。macOS 原生接口使用 CGO，其他目标使用纯 Go。

```sh
bun install --frozen-lockfile
bun run generate
bun run dev

bun run test:go
bun run test:web
bun run typecheck
bun run build
```

脚本优先使用项目 `.tools/go/bin/go`，否则使用 PATH 中的 Go。`bun run dev:web` 仅为浏览器预览；实时采集需要桌面应用。

在目标系统/架构的主机上构建，产物位于 `build/<os>-<arch>/`。具体四种构建命令见 [英文 README](README.md#test-and-build)。

## CI 与发布

宣传网站位于 `website/`，默认英文，`zh/` 为独立静态中文页面（旧 `?lang=zh` 链接会跳转）。修改后执行 `bun run build:website` 生成中文 HTML、元数据、Markdown 与站点地图。运行 `python3 -m http.server 4177 --directory website` 后访问 `http://localhost:4177/` 即可预览；部署后的页面不依赖 CDN 或服务端运行时。推送网站改动后，`pages.yml` 自动部署到 [GitHub Pages](https://rickyshin93.github.io/RockshinOps/)。

推送 `main`、提交 PR 或手动触发后，GitHub Actions 会测试并构建 macOS arm64、macOS amd64、Windows amd64 和 Linux amd64。安装包保留为构建产物。

发布时修改 `package.json` 的版本并提交，再推送对应 `v<版本>` 标签。同时在 `CHANGELOG.md` 增加对应的 `## <版本>` 条目。CI 核对标签版本，等待四个平台的测试、构建和更新包验签全部通过后，再创建 Release、上传安装包、更新包和校验文件。发布使用仓库内置 `GITHUB_TOKEN`；标签构建还需要仓库 Secret `MYGO_UPDATER_PRIVATE_KEY`。PR 和非标签构建不注入签名密钥。

更新公钥和发布仓库位于 `mygo.config.ts`；原始私钥须在 Git 之外安全备份，更换密钥会使已安装版本无法接受后续更新。本机签名构建通过 MyGo 的 `MYGO_UPDATER_PRIVATE_KEY` 凭据入口提供私钥，禁止提交私钥。检查间隔由 `rockshinops.json` 的 `updateIntervalSeconds` 定义，默认 86400 秒。首版通过 GitHub 的 `releases/latest/download/update-<平台>.json` 分发完整更新包，不生成增量补丁。

## 参数、偏好与数据

根目录 `rockshinops.json` 集中配置刷新周期、历史长度、超时、扫描目录与数量上限；嵌入应用，修改后需重新构建。`defaultMenuBarItems`、`defaultLanguage` 和 `defaultUpdateUseSystemProxy` 定义首次运行默认值。`scanTargets` 按 `darwin`、`windows`、`linux` 分别配置；`~/` 展开为当前用户目录。

用户偏好保存在 `os.UserConfigDir()/RockshinOps/preferences.json`；macOS 对应 `~/Library/Application Support/RockshinOps/preferences.json`。旧设置没有语言字段时默认跟随系统；损坏设置或保存失败会明确报错，不静默重置。

数据仅在本机读取，无分析上报、远端上传、提权辅助程序或 HTTP IPC 服务。权限限制可能导致数据不完整。

- 内存使用二进制 GiB/MiB；macOS 进程使用 `phys_footprint`，Windows/Linux 使用 RSS，共享页可能重复计入。Windows/Linux 系统已用为总内存减去系统报告的可用内存；Windows 交换空间指页面文件。
- 磁盘容量为用户主目录所在卷当前用户可写的空间，使用十进制 MB/GB/TB，不包含潜在可回收空间，不重复累计 APFS 共享卷。
- 进程 CPU 以单逻辑核心 100% 计，可以超过 100%；系统 CPU 按全部核心加权。
- 网络按平台识别硬件接口（macOS `en*`、Windows 硬件标志、Linux sysfs），虚拟接口单列。macOS 连接用 `lsof` 与两次 `nettop` 采样按 PID、协议和两端地址唯一匹配，采样间隔由 `connectionSampleIntervalSeconds` 配置，默认 1 秒；延迟为系统报告的 TCP RTT，不是 ping，新连接或计数器重置时暂无速率。Windows 系统表和 Linux procfs 当前仅提供套接字信息。采集不提权、不查询远端 DNS、不主动探测展示的地址。
- 磁盘 I/O 使用 macOS 块驱动、Windows 固定卷、Linux 硬件块设备计数；排除分区与虚拟叠加重复。计数关闭或无权限时显示不可用，不通过注册表启用计数。
- 空间分析按实际占用计算，不跟随符号链接、不跨卷，硬链接只计一次；APFS 克隆可能重复计入，快照和可清除空间不归属到文件夹，结果不等于可安全释放的空间。Windows 使用逻辑大小。

源码结构与完整说明见 [README](README.md#source-layout)，进度和验收边界见 [STATUS.md](STATUS.md)，参与开发见 [CONTRIBUTING.md](CONTRIBUTING.md)。项目使用 [MIT 许可证](LICENSE)，依赖声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

## 搜索与 Agent 读取

官网中英文页面均直接返回完整 HTML，无需执行 JavaScript。[中文 Markdown 产品说明](https://rickyshin93.github.io/RockshinOps/zh/index.md) 和 [llms.txt](https://rickyshin93.github.io/RockshinOps/llms.txt) 提供与可见页面一致的功能、下载和平台限制。配置了 canonical、双向 hreflang、软件结构化数据和 `sitemap.xml`。Google Search Console 的站点验证与站点地图提交需由拥有者完成；不保证搜索收录、排名或 AI 引用。GitHub Pages 项目目录中的 robots.txt 不能控制域名根目录，因此不放置无效的抓取规则。

## 更名衔接（尚未发布）

新构建的 App、可执行文件、安装包统一使用 RockshinOps，应用标识为 `dev.rockshinops.desktop`。旧更新器会重新启动旧可执行文件路径，因此更名首版需要手动安装一次。启动时仅在新文件不存在时，将旧 `LocalOps/preferences.json` 和 `LocalOps/menu-bar.json` 复制到 RockshinOps 配置目录，并保留原文件。macOS 权限可能需要重新授予。已发布的 0.2.4 文件名保持不变，请以发行页实际附件为准；更新签名公钥不变。
