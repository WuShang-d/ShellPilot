# 跨 Shell 技术差异调研（Zsh / Bash / Fish / PowerShell）

> 调研时点：2026-12-11。结论基于各 shell 官方手册、PSReadLine/PowerShell 源码、ble.sh 源码与 wiki、zsh-autosuggestions 源码、Atuin 的 shell 集成脚本。
>
> **未在本机实机验证**：macOS 自带 bash 为 3.2，未安装 fish / pwsh；Bash、Fish、PowerShell 的行为性结论来自文档与源码，标注为 UNVERIFIED 之处请以实际测试为准。`bash-edit-line` 项目未找到（404），Bash 上限分析基于 ble.sh 与 Atuin 的 Bash 集成。

本文档只关心一件事：**ShellPilot 的「内联灰字建议 + 输入期异步刷新 + 按键接受」这套 UX，在各 shell 上能做到什么程度，代价是什么**，以及由此对 Core / Adapter 的划分意味着什么。

## 1. 各 Shell 扩展点摘要

### Zsh（本项目 MVP 目标，已验证）

ZLE 是四家里天花板最高、也最「正统」的行编辑器插件 API：

- `POSTDISPLAY` 显示光标后的非缓冲文本，配合 `region_highlight` 上灰色（上色用 `zle_highlight` 或 `region_highlight`；zsh-autosuggestions 用前者默认 `fg=8`）。
- `zle -F fd handler` 是四家中**唯一原生提供「行编辑期间 fd 就绪回调」**的机制；`-w` 变体注册为 widget，可改行并重绘。这正是本项目采用的机制（详见 `zle-feasibility-experiment.md`）。
- 生命周期 `precmd` / `preexec` / `chpwd` / `zshaddhistory` + `add-zsh-hook`。
- 传输：`zsh/net/socket` 的 `zsocket` 可直连本地 daemon。

### Bash

- readline 只给 `bind -x`（`READLINE_LINE` / `READLINE_POINT` 可读写）。**没有任何 fd/定时器 API，也没有 POSTDISPLAY 之类的非缓冲显示区**——原生 bash 无法显示光标后灰字。
- `PROMPT_COMMAND`（5.1+ 可数组）= precmd；无原生 preexec，靠 `trap DEBUG` 或 `bash-preexec`（iTerm2/Ghostty/WezTerm/Atuin 生产在用），坑多（每命令触发、子 shell、插件互相覆盖 trap）。
- **ble.sh 才是 Bash 的真实上限**：用 `bind -x` 接管全部字节、自建行编辑器；异步靠 `read -t 0` 轮询 stdin + `ble/util/idle.*` 协程（widget 返回 148 挂起）+ `ble/util/bgproc` 后台进程 fd 对。代价是接管 `trap`/`read`/`bind` 等内建，API 标注可能变化。
- 因此 Bash 适配器二选一：**裸 bash**（只有「按键唤起建议 + 回填 READLINE_LINE」，无内联灰字，Atuin 同款），或**依赖 ble.sh**（可得完整内联体验）。

### Fish

- 原生 autosuggestion 很成熟（历史/补全/路径，灰字，→ 接受），但**没有第三方注入建议的 API**：`commandline` 只能读写缓冲，不能设置「建议」；社区请求（#2186，2015 年至今 open）明确被维护者拒绝，理由是「不愿在 autosuggestion 路径跑自定义代码，尤其怕把输入发到网络」。
- 可行路径只有 `bind` 自定义键 → 同步调用本地 daemon → `commandline -r/-i` 回填 + `repaint`。输入期自动建议会阻塞输入，**不建议**。
- 生命周期是四家中最好的：`fish_preexec` / `fish_postexec`（`$status` 即退出码）/ `fish_posterror` / `fish_cancel`。
- fish 4.0+ 原生发出 OSC 133，是唯一开箱即用的输出捕获来源。

### PowerShell

- PSReadLine 2.2+ 支持 `ICommandPredictor` 插件接口（C# 类库，`SubsystemManager.RegisterSubsystem` 注册），内联灰字、→ 接受、词级接受都有。
- **硬约束**：源码里 `GetSuggestion` 在每次输入变化时被调用，与 `Task.Delay(20ms)` 赛跑取结果——**必须 20ms 内返回**。所以 predictor 不能在 `GetSuggestion` 里同步等网络；正确模式是 `OnCommandLineAccepted` 时后台预取，`GetSuggestion` 只从缓存取或返回空。
- 生命周期：`prompt` 函数（可发 OSC 133）、`OnIdle` 事件、`OnCommandLineAccepted/Executed`。
- Windows IPC：Go 的 `net` 自 1.12 起支持 AF_UNIX（Win10 1803+），老系统回退命名管道（`go-winio`）。

## 2. 能力矩阵

| 能力 | zsh | bash | fish | powershell |
|---|---|---|---|---|
| 光标后内联灰字 | ✅ 成熟 | ❌ 原生无 / ✅ 依赖 ble.sh | ✅ 仅内置来源 | ✅ PSReadLine InlineView（插件源） |
| 输入期异步更新 | ✅ `zle -F`（唯一原生 fd 事件） | ⚠️ 原生无 / ble.sh 轮询+idle+bgproc | ❌ 自定义只能按键触发 | ⚠️ 20ms 硬超时，需后台预取 |
| 按键接受 | ✅ widget 并入 BUFFER | ✅ bind -x 写 READLINE_LINE | ✅ bind + commandline | ✅ AcceptSuggestion |
| preexec | ✅ 精确 | ⚠️ DEBUG trap / bash-preexec | ✅ 原生 | ⚠️ 无等价 |
| 退出码 | ✅ precmd `$?` | ⚠️ PROMPT_COMMAND `$?` | ✅ fish_postexec `$status` | ✅ prompt `$?` |
| 输出捕获 | ⚠️ 需注入 OSC 133 | ⚠️ 同上 | ✅ 原生 OSC 133（4.0+） | ⚠️ 需 profile 注入 |
| 扩展点稳定性 | 高 | 低（裸）/ 中（ble.sh） | 高（但无建议注入 API） | 高（20ms 是硬设计） |

## 3. 跨切面

- **按键冲突**：zsh 靠「包装 widget + 约定数组」；bash `bind -x` 同键覆盖无分层（最易 clobber）；fish 有 `--user/--preset` 分层（最好）；PowerShell 靠 `Set-PSReadLineKeyHandler` 覆盖。
- **异步原语**：zsh `zle -F` 最干净；bash 靠 ble.sh；fish 只能用 `commandline -f repaint`（无输入期后台回调）；PowerShell 靠后台预取。
- **输出捕获**：OSC 133 是唯一跨 shell 的终端级约定，fish 4.0+ 原生，其余需在 prompt 前后注入。不支持 OSC 133 的终端上，「daemon 旁路上报 (cwd, command, exit)」更可靠（Atuin 模式）。

## 4. 对架构的直接含义

**放共享 Go core**：
1. 统一的上下文/事件 schema（cwd、命令、退出码、耗时、最近历史；OSC 133 不可得时的旁路上报）。
2. 建议生成、缓存、去重、按「输入版本号」取消过期请求——直接对齐各 shell 的取消语义。
3. 传输抽象：Unix socket（zsh `zsocket`、Go daemon 都支持）+ Windows AF_UNIX，老 Windows 回退命名管道。仅本机回环 + ACL 保护。
4. 行式 JSON + 请求 id 协议（各 shell 适配器只能同步 `read`/`print`，用不了 gRPC）。

**放 per-shell adapter（薄壳）**：输入读取与显示、生命周期钩子映射、按键绑定与去冲突、能力探测与降级开关。

**可接受的 UX 降级**：
- zsh：不降级（目标体验）。
- PowerShell：接受「建议有按键级延迟」，InlineView 下用户几乎无感。
- Bash：装 ble.sh → 目标体验；裸 bash → 「按键唤起建议 + 回填命令行」，明确告知无内联灰字。
- Fish：接受「按键触发建议 + commandline 回填」，内联灰字仅限内置来源。

**一个明确的取舍**：把「内联灰字」定义为 zsh / ble.sh / PowerShell / fish-内置 四档能力，其余一律走「快捷键 → daemon 建议 → 回填」的统一 fallback。这样 Go core 只需一套建议 API，各 adapter 只实现「如何读行、如何写行、如何显示」。

## 5. 对本项目当前设计的校验

- 本项目的 Core/Adapter 划分与上述结论一致：Core 不含任何 shell 特定逻辑，adapter 只做采集/渲染/交互。
- 行式 JSON + 请求 id 的选择正确；单连接「请求即取消」也对齐了各 shell 的取消语义。
- 但**当前协议没有「输入版本号」**：目前用 adapter 侧的「buffer 快照比对」做陈旧判定（可行，已验证）。跨到多 shell 时，daemon 侧按版本号去重会更稳——这是后续演进项，不是 MVP 必需。
- **Bash 适配器不要假设能出内联灰字**。届时按上面「二选一」决策，并把降级写进文档。

## 参考来源（摘要）

- Zsh ZLE / Functions / Modules 手册；zsh-autosuggestions 源码 `src/async.zsh`、`src/widgets.zsh`
- Bash 手册（bind / READLINE_LINE / PROMPT_COMMAND / trap DEBUG）；bash-preexec；ble.sh（Internals、Manual §1/§4/§7、Devel §1、`lib/util.bgproc.sh`）
- Fish：`commandline`、`bind`、events、4.0 relnotes（OSC 133）；issues #2186、#11257
- PowerShell：PSReadLine（`ICommandPredictor`、`Prediction.Views.cs`、`CommandPrediction.cs` 的 20ms 赛跑）、`PSEngineEvent.OnIdle`；Windows Terminal shell integration（OSC 133）；Go AF_UNIX on Windows
- Atuin 的 `atuin.{bash,zsh,fish}` 集成与 daemon 设置