---
name: rockshinops-verify
description: 在 RockshinOps 仓库复现、排查和回归主窗口页面、启动器、电池弹窗、原生菜单栏、系统快捷键、安装版前台焦点、Dock 点击重开、MyGo 调用、布局和国际化问题。结合无头 Chrome、固定采样、Go 测试和 macOS 构建证据验收。替换用户安装和发布另按仓库流程处理。
---

# RockshinOps 验证

从仓库根目录运行。先读 `AGENTS.md`、`STATUS.md` 和 `FEATURE_MAP.md`，按用户操作定位页面、MyGo 调用和 Go 实现。依赖缺失时执行 `bun install --frozen-lockfile`。浏览器使用 Node.js 24 和本机 Chrome。Go 版本和原生构建要求见 README。

## macOS 原生验证

在已登录的 macOS 会话运行 `bun run verify:native`。按终端 `Native evidence` 指向的 `verification.log` 检查失败步骤。单独复跑桌面链路用 `sh scripts/go.sh test . -run '^TestNativeDesktop$' -count=1 -v`。

- 从 `desktop_tray.go` 跟踪原生菜单和偏好更新。核对 NSStatusItem 图像、提示和中英文菜单，检查菜单跟踪结束后再刷新的行为。关窗后比较 `monitor.Current().UpdatedAt` 和原生更新时间。
- 从 `desktop.go` 跟踪隐藏、重开、取消回收和退出。测试通过 AppKit 发送关闭和菜单操作，直接调用空闲回收逻辑及应用激活回调。启动器另外覆盖首次创建和取消退出。
- 从 `launcher.go` 和 `menu_bar.go` 跟踪快捷键注册、冲突回滚和释放。子进程使用临时主目录，短暂注册 Control＋Option＋Shift＋F18、F19。Carbon 事件仅送到本进程。升级 MyGo 后若事件失效，先核对其热键 ID 分配和事件签名。
- `native_verification_darwin_test.go` 使用透明、忽略鼠标且不激活的原生窗口。菜单栏管理器的移动与捕获另用 `internal/menubar` 的隔离用例。前台行为用下面的独立命令验证。

## 安装版与候选包

仅在明确要求前台验证或发版验收时运行。先说明会切换窗口并发送系统按键。日常 `bun run verify` 保持后台运行。

1. `bun run verify:installed --check` 只检查安装、权限和快捷键配置。实际执行 `bun run verify:installed` 时保持桌面空闲。按终端 `Installed evidence` 路径记录版本、PID、快捷键和各场景结果。
2. 定向复现时，`--launcher` 检查全局按键送达、Esc 归还输入和重复唤起收起。`--focus` 先保留可见主窗，从其他窗口唤起启动器，再打开应用。核对 `AXFocusedWindow` 等于主窗口且启动器消失。仅凭进程在前台无法证明焦点正确。`--dock` 通过 `AXPress` 点击匹配应用 URL 的 Dock 图标。未固定图标可能在关窗后消失，日志中的 `SKIP` 和 Launch Services 结果要分开报告。
3. 修复后构建对应架构，用 `bun run verify:installed --candidate build/darwin-arm64/RockshinOps.app --focus` 等命令复跑。不带场景参数覆盖三组操作。候选包使用独立身份、临时配置和 Control＋Option＋Space。明确区分当前安装和候选副本，系统事件与物理键鼠分开报告。
4. 前台测试失败先核对日志的前台 PID 时间线和输入角色。WebKit 可能把搜索框暴露为 `AXComboBox`。切换到其他应用造成的中断应保留失败证据。为主窗口激活行为补充 `TestNativeDesktop`，让后台检查也能捕获回归。

## 浏览器复现与修复

1. 先记录语言、窗口尺寸、初始数据、操作和期望。运行 `bun run verify:browser processes connections` 等定向检查。主窗口用 `src/views.ts` 中的页面 ID，启动器设置用 `launcher`，独立窗口用 `launcher-panel` 或 `battery-panel`。不带参数运行所有入口。
2. 脚本自动构建当前前端，在独立无头页面加载产物。英文主窗口取最小尺寸 900×600，中文取默认尺寸 1250×820。查看终端 `Browser evidence` 指向的目录，按 `report.json` 中的入口和语言检查断言栈、截图、布局溢出、控制台错误与调用顺序。
3. 现有场景未覆盖用户操作时，在 `scripts/verify/scenarios.mjs` 增加可失败的交互断言。优先使用可访问角色、稳定 ID 和 `data-*`。等待具体状态变化。核对导航、结果、焦点或回调值，避免只判断页面打开。
4. 先在 `src/mygo.ts` 和 Go 端核对实际字段与事件，再修改 `scripts/verify/mygo.mjs` 中的合成数据。未登记调用会失败。保留这项检查，核实意外调用的来源。用 `window.fixture.emit` 模拟事件，用 `sampleCPU` 推进采样。危险操作验证确认内容、取消路径及没有发生写入。
5. 复现后修复对应实现，原样复跑并比较两次报告。绑定由 MyGo 生成。接口变化时从 Go 源头修改，再运行 `bun run generate` 并核对差异。

## 选择验收范围

- 规范变更运行 `bun run check:ui`，涵盖入口登记、MyGo 导入、布局、控件和文案。新增限制时补允许和拒绝的样例。完整前端单测用 `bun run test:web`。
- 组合验证用 `bun run verify`，包含规范、类型、相关 Go 测试、macOS 原生验证和全部浏览器场景。其他平台明确跳过 macOS 验证。额外的采样、设备和清理测试按 `FEATURE_MAP.md` 选择。例如计算器输入联动用 `sh scripts/go.sh test . -run Calculator -count=1` 核对实际计算与历史行为。
- Apple Silicon 上用 `sh scripts/mygo.sh build -platform darwin/arm64` 验证绑定、前端构建和打包。记录实际运行的原生场景和构建目标。

报告已测入口、失败和修复、复跑命令、证据路径和未验证项。浏览器模拟的是 MyGo 桥和 `appicon:` 资源。系统权限、剪贴板交接、物理充电和跨平台行为要单独验收。
