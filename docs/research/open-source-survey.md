# 相关开源项目调研

> 调研时点：2026-12-11。通过直接抓取仓库源码/README/docs 核实（当时 GitHub API 限流，搜索不可用）；无法核实处标注 UNVERIFIED。
>
> 目的：借什么、不重复造什么、本项目真正要解决的问题是什么。

## 1. zsh-autosuggestions（MIT）

**是什么**：纯 zsh 脚本插件，无守护进程、无 IPC。包装 ZLE widget。

**可借**（已读源码）：
- 渲染：`POSTDISPLAY` + `region_highlight`（`fg=8`）灰字。
- 异步：`exec {fd}< <(...)` 进程替换 + `zle -F $fd handler`；新请求先关旧 fd、杀旧子进程。
- 节流：`KEYS_QUEUED_COUNT` / `PENDING` 有排队按键就不发请求。

**关键约束**：`_zsh_autosuggest_suggest` 只取 `suggestion#$BUFFER` 的后缀——POSTDISPLAY **只能表达「前缀不变的后缀补全」**。这与本项目实测一致：本项目因此在 `predict` 引擎把模型返回的整条命令**规范化为后缀**（见 `internal/predict/predict.go` 的 `suffixOf`），不构成延长的建议直接静默。

**不解决**：无上下文、无 LLM、无整行重写。

## 2. zsh-autocomplete（MIT）

异步补全**列表**（非 ghost text）。可借：`line-pre-redraw` 挂载、防抖 + 超时 + 同状态去重、在途取消、与 zsh-autosuggestions 的 POSTDISPLAY/region_highlight 共存的做法。

## 3. Atuin（MIT）

**架构范本**：真正独立的 daemon（Unix socket + gRPC/tonic、launchd/systemd 自启动、pidfile）。shell 侧 `atuin init zsh` 输出脚本，preexec 拿 id、precmd 后台上报 `$?`/耗时。区分 `AUTHOR_KIND=user|agent`，是本项目「AI 生成 vs 用户输入」账本的范本。

**重要事实**：Atuin 的「自然语言→命令」（Atuin AI）**已被删除**（v18.25.0，PR #4764）。所以它是 daemon/历史基础设施范本，**不是 NL→命令的现成实现**。

**输出捕获**：可选 `pty-proxy`，用自定义 OSC 标记命令输出边界。

## 4. Carapace（Apache-2.0 / MIT）

**Go 核心 + 多 shell 适配器「代码生成」的最强先例**：每 shell 一个 Go 包生成 snippet，二进制被 shell 回调，控制字符分帧输出。本项目可照抄「core 内含每 shell 模板 → `shellpilot init <shell>` 打印脚本 → 脚本回调 core」的结构。它是同步 Tab 补全，不能照抄交互。

## 5. nsh

不存在成规模的「AI 终端 nsh」。最接近的是 nuta/nsh（Rust，一个**新 shell**，与本项目「不做新 shell」定位相反）。另有 longbridge/nsh（跨端 UI 框架，重名）、carlos-anpr/nsh（0 star）。

## 6. VS Code Shell Integration（脚本 MIT）

OSC 633 / 133 A/B/C/D 标记命令边界、退出码、cwd，**不需要额外 PTY 代理**——因为 VS Code 自己是 PTY 所有者。本项目不拥有终端，不能从自己输出流里读 OSC；但 adapter 可以主动发这些标记，同时经 socket 上报 core。依赖终端配合，不解决建议渲染。

## 7. Warp（客户端 AGPL-3.0，`warpui*` MIT）

客户端已开源（~66k star），自研终端 + blocks 模型，shell bootstrap 发自定义 OSC。**代码基本不可复用**：AGPL 对非 AGPL 的 Go core 传染边界模糊。架构可读，Not 可拷。

## 8. McFly（MIT）

precmd + 临时历史文件 + 单独 `add` 进程；上下文特征（cwd/前序命令/成功与否）作排序信号。可作本项目本地候选生成器的参考。注意 `mcfly add` 在 precmd 里是同步的（已知卡顿点），Atuin 改为后台 `&`，本项目应采后者。

## 9. thefuck（MIT）

手动 `fuck` 触发，规则库 + 上一条命令 + stderr → 修正命令。规则集思路可移植；交互形态落后一代（必须显式触发、同步阻塞）。

## 10. fish 内建 autosuggestions（GPL-2.0）

「先置灰、只接受前缀匹配、陈旧结果丢弃」的完整语义；debounce + 后台线程 + 主线程合并。**GPL 代码不可拷入非 GPL 的 Go core**，只学设计。

## 11. PSReadLine Predictive IntelliSense（BSD-2-Clause）

未来 PowerShell adapter 的标准扩展点是实现 `ICommandPredictor`，而非自包 PTY。InlineView 的「追加彩色后缀 + 精确擦除 + 宽度截断」逻辑可照抄。

## 12. 其他

- **inshellisense**（MIT）：把用户 shell 包在自己的 PTY 里做 IDE 式建议——说明「不改 shell 也能画建议」的路只有包 PTY。本项目不做。
- **Fig → Amazon Q CLI**：spec 仓库 MIT，Q CLI 已停止维护。
- **aichat**（MIT/Apache）：NL→命令 + OpenAI 兼容本地 server，提示词组织可参考。
- **zoxide**：Rust 二进制打印 shell 片段的分发方式，可参考。

## 借用 vs 自建（汇总）

| 能力 | 已验证做法 | 许可结论 | 本项目必须自建 |
|---|---|---|---|
| 行内灰字 | zsh-autosuggestions（POSTDISPLAY + region_highlight） | MIT，可复用 | 把模型输出约束成后缀；整行重写需另做 |
| 逐键异步 | 进程替换 + `zle -F`，取消在途请求 | MIT，可复用 | 面向 LLM 的 debounce/超时/取消/版本号/缓存 |
| Go 核心 + 多 shell adapter | Carapace | Apache/MIT，可复用 | 适配器协议本身（Carapace 是同步 Tab） |
| daemon + socket + 自启动 | Atuin | MIT，可复用 | 面向建议会话的轻量协议（不用 gRPC） |
| 生命周期/退出码 | Atuin / McFly / fish | MIT 可复用 | 统一跨 shell 事件模型 |
| NL→命令 | aichat；Atuin AI 已删除 | 参考提示词 | 提示词 + 上下文组装 + 危险命令分级 |
| 错误纠正 | thefuck 规则库 | MIT 可移植规则 | 无 PTY 时如何拿到 stderr |
| 命令输出捕获 | OSC 133 注入 / pty-proxy | — | **MVP 明确的取舍**：要么只有 exit code，要么可选 PTY proxy |

## 结论

1. 渲染层有现成最佳答案（zsh-autosuggestions，MIT），本项目已采用，并因此把建议约束为「后缀」。
2. 异步骨架照抄 zsh-autosuggestions，但调度逻辑（debounce/取消/缓存/降级）必须自建。
3. daemon（Atuin）+ 多 shell adapter（Carapace）可组合成骨架，许可友好。
4. 最大未解项是「无终端所有权的输出捕获」——MVP 已明确不做（见 `docs/DECISIONS.md` D5）。
5. Atuin AI 退场是信号：本项目差异化应落在「上下文 + 永不自动执行 + 跨 shell 一致」，而不是「再做一个 AI 命令生成器」。

## 与实测的一处差异

调研报告称「POSTDISPLAY 只能表达前缀不变的后缀」。本项目的真实 PTY 测试与之一致：`git` 输入时规则建议是 `status`（后缀），但本次修正前 adapter 直接把它当后缀拼在 `git` 后，导致显示 `gitstatus`（缺空格）。修正后规则/provider 都返回完整命令，引擎统一截成后缀（`git` → `" status"`），屏幕上正确显示 `git status`。见 `internal/predict/predict_test.go` 的 `TestModelFullCommandBecomesSuffix` 与 `scripts/pty-smoke.py`。