# ShellPilot 设计决策记录

每条决策写清楚：要解决什么真实问题、考虑过哪些方案、为什么选这个、如何验证。后续决策只追加，不悄悄改写历史。

---

## D1. 第一版只做 macOS + Zsh

**问题**：跨 Shell 是产品愿景，但每多一个 Shell，交互实现和测试成本都线性上升；在没有验证「建议到底有没有用」之前铺开，是在给未验证的需求写代码。

**方案**：先只做 Zsh。Core 用 Go 实现且与 Shell 无关；adapter 用 Zsh 原生机制。

**理由**：Zsh 的 ZLE 提供了本机最快的异步内联渲染通道（见 D4），能最快得到一个每天真正用得上的闭环。跨 Shell 差异已经调研并记录（见 `docs/research/`），架构不为此提前抽象。

**验证**：MVP 验收标准是「在真实 Zsh 会话里，每天使用无阻塞、建议偶尔有用」。达成即证明方向，再谈下一门 Shell。

---

## D2. Core 与 Shell 通过 Unix socket 单行 JSON 通信

**问题**：Shell 脚本里跑 LLM 请求会阻塞输入；模型配置、缓存、超时逻辑也不该散落在各 Shell 的脚本里。

**方案**：独立常驻进程 `shellpilotd`，adapter 通过 Unix socket 与之通信。一个连接 = 一次请求 + 一次响应，随后关闭。

**理由**：
- 连接即请求，**取消**就是关闭连接，daemon 不需要维护每客户端会话状态。
- 单行 JSON 便于用 `nc`/调试工具手工验证，协议极小。
- 与 Shell 解耦，未来 Bash/Fish/pwsh adapter 复用同一 Core。

**代价**：多一个常驻进程的生命周期管理（启动、单实例、清理 socket 文件）。用 `flock` + 存活检测处理。

**验证**：`go test ./internal/daemon` 覆盖 ping/predict/错误；手工用 `nc -U` 可对话。

---

## D3. 混合预测：规则先行，LLM 兜底，宁可沉默

**问题**：每次按键都调 LLM，延迟高、成本高、体验差，还违背「AI 不可用时退化为普通 Shell」。

**方案**：`predict` 引擎先跑本地规则；规则无法给出高置信建议时，才调用模型。任何一环失败或超时都返回「无建议」而不是报错。

**理由**：规则能覆盖高频、确定性强的场景（例如 `git add`→`git commit`、`cd` 后列目录），延迟近乎为零；LLM 覆盖规则说不清的情况。让两层的收益互补，而不是互相替代。

**验证**：单元测试分别验证规则命中、规则未命中转 LLM、LLM 失败降级。

---

## D4. 用 `zle -F -w` widget 处理器做无按键异步刷新

**问题**：建议要在用户停顿时就出现（无需按键），且不能阻塞输入。

**方案**：Zsh adapter 在 `zle-line-pre-redraw` 里记录 buffer、发起请求，用 `zle -F -w` 注册 **widget** 处理器；处理器读回复、用快照比对丢弃陈旧结果、设置 `POSTDISPLAY` 后 `zle reset-prompt`。

**理由**：这是本机实验中唯一在「无按键」时能把建议刷上屏幕的机制（见 `docs/research/zle-feasibility-experiment.md`）。非 widget 处理器、`zle -R`、纯 pre-redraw 重绘均验证失败。

**代价**：处理器里不能读 `$BUFFER`，必须缓存；必须自己做陈旧判定与取消。

**验证**：真实 PTY 实验已复现；adapter 集成测试继续覆盖。

---

## D5. MVP 不捕获终端输出

**问题**：错误恢复、复杂上下文都需要上一条命令的输出，但可靠捕获输出在纯 Zsh 层做不到（重定向会破坏交互性），需要 PTY 代理或终端支持 OSC 133/633，复杂度与兼容性代价大。

**方案**：MVP 只采集退出码、最后一条命令、cwd，不采集输出。错误恢复场景先用退出码与最后命令提供粗糙但可用的建议。

**理由**：不为一个尚未验证价值的子系统引入复杂代理层。等 MVP 证明价值、且确定主要终端后，再评估 OSC 133 或 PTY 方案。

**验证**：MVP 验收不包含「理解输出」；这一项作为后续阶段评估项列出。

---

## D6. 配置用 TOML，存储暂不引入数据库

**问题**：需要用户可编辑的配置；需要存历史吗？

**方案**：配置用 TOML。MVP 不引入 SQLite——历史命令 Shell 自己已有，规则预测所需的「最近命令」由 adapter 从当前会话传入。

**理由**：YAGNI。数据库一旦引入就有 schema 迁移、路径、并发读写等长期成本；MVP 的规则预测不需要它。

**验证**：当出现「需要跨会话、跨进程共享的状态」这一真实需求时再引入，并记录新决策。

---

## D7. 下一个 Shell 优先考虑 PowerShell 或 Bash+ble.sh，而不是 Fish

**问题**：Phase 4 要加第二个 Shell。选错的话，要么做不出内联 UX，要么被某 shell 的插件生态绑死。

**调研依据**（见 `docs/research/cross-shell-analysis.md`）：
- **Fish** 原生 autosuggestion 成熟，但**没有第三方注入建议的 API**，上游明确拒绝（#2186）。第三方只能做「按键触发 → 回填命令行」，做不出输入期自动建议。
- **Bash** 原生只有 `bind -x`，无 fd 事件、无 POSTDISPLAY，做不出内联灰字；要完整体验须依赖 ble.sh（接管整个行编辑器，API 仍标注可变）。
- **PowerShell** 有 `ICommandPredictor` 公开接口，能出内联灰字、按键接受；约束是 `GetSuggestion` 必须 20ms 内返回，需后台预取。可做到接近 Zsh 的体验。

**方案**：暂定 PowerShell 为第二目标（体验最接近），Bash 作为「裸 bash 降级 + 可选 ble.sh 增强」两档实现。

**理由**：优先选一个能真正验证「Core 与 Adapter 分离是否成立」的目标。如果第二 Shell 只能做按键回填，学到的东西少，还会让人误以为架构只适配了 Zsh 的豪华 API。

**验证**：第二个 adapter 跑通后，确认 Core 无需改动、只需 adapter 侧新增文件；并记录该 shell 的 UX 上限。

## D8. 协议暂不加「输入版本号」，用 adapter 侧快照比对

**问题**：陈旧预测的丢弃需要判定「回复是否还对应当前输入」。

**方案**：MVP 里由 adapter 缓存「请求时的 buffer 快照」，回复到达时比对，不等则丢弃。协议里不加版本号字段。

**理由**：单 shell、单连接、请求即取消的模型下，快照比对已被真实 PTY 验证足够。版本号是给「多 shell、daemon 端并发去重」准备的，现在加就是为未验证的需求提前建抽象。

**代价**：每个 adapter 都要自己实现快照比对。等第二个 adapter 落地、若确实重复且易错，再评估把版本号移进协议（届时记录新决策）。

## D9. 在 adapter 做 150ms 可取消防抖

**问题**：初始骨架每次 buffer 变化都会立即启动客户端；快速输入会产生一串必然过期的本地进程和模型请求。

**方案**：每次输入变化启动一个只做 `sleep 0.15` 的轻量进程替换，先把子进程 PID 交给 adapter；新按键关闭 fd 并杀掉旧子进程。只有安静期后仍存活的最后一个计时器才启动 `shellpilot` 客户端。可用 `SHELLPILOT_DEBOUNCE_SECONDS` 调整。

**理由**：防抖必须发生在 Go 客户端启动之前，否则虽然 daemon 能取消模型，仍要付每键一次 Go runtime 启动成本。实现沿用 zsh-autosuggestions 的「进程替换 + PID + zle -F」已验证路径，不引入常驻计时器或新依赖。

**代价**：每键仍有一个很轻的 zsh fork；PID 行需要一次立即返回的本地 read。二者都不做网络或磁盘工作。

**验证**：`scripts/pty-smoke.py` 对两次输入 burst 断言恰好只有两次客户端调用，同时保留停手显示、stale 丢弃和接受行为。

## D10. 上下文只做有界标志；最近命令显式 opt-in

**问题**：模型需要项目与近期操作才能减少泛化答案，但命令历史可能含 token/密码，读取项目文件也会扩大隐私面和 prompt injection 面。

**方案**：daemon 只 `stat` 当前目录内固定白名单标志（如 `go.mod`、`package.json`、`.git`），不读取内容、不递归。adapter 保留当前会话最近 5 条命令；OpenAI-compatible provider 默认不发送它们，只有 `include_recent_commands = true` 才发送。无论是否开启，命中常见 credential 形状的 last/recent command 整条丢弃。

**理由**：文件名信号足以告诉模型项目类型，成本和泄漏面都有限；最近命令的质量收益值得实现，但远程发送必须由用户明确选择。整条丢弃比尝试局部遮盖更不容易漏 secret。

**代价**：敏感模式检测只是保守防线，不是 DLP；用户开启最近命令后仍应理解命令文本会发送到所配置的 provider。

**验证**：单测覆盖项目标志、credential 过滤和默认不发送；mock-provider smoke 检查结构化 JSON 中只有启用后的最近命令和 `go.mod` 文件名。

## D11. 反馈默认关闭，只持久化聚合数字

**问题**：第一阶段的关键结论必须来自真实接受率与延迟，而不是主观感觉；但记录命令正文或 prompt 会违反隐私目标。

**方案**：可选 `[feedback] enabled = true`。daemon 只保存显示/接受/忽略计数、rule/LLM 来源计数和固定延迟桶；不保存命令、cwd、请求 ID、prompt 或模型输出。结果由 adapter 附在下一预测请求上，不在 ZLE widget 里另起进程；只有 client 的显式 wire ack 才清除待发送结果，daemon 暂时不可用时会随下一请求重试。每会话单调 sequence 水位拒绝晚到旧请求；持久化先写临时快照再提交内存状态，失败仍可重试。`shellpilot --stats` 查看聚合。

**理由**：这是回答「用户会不会保留它」所需的最小证据。一个 0600 权限的 JSON 文件足够，不引入 SQLite。

**代价**：shell 在最后一次反馈发出前退出，会留下一个内存中的 unresolved candidate（daemon 重启即丢弃）；持久化统计只把 adapter 明确确认已显示且 accepted/ignored 的建议纳入接受率。

**验证**：store/daemon 测试覆盖幂等与持久化；mock smoke 验证一 accept、一 ignore，并断言反馈文件不含命令或 cwd。

## 待定问题（不在此阶段决定）

- 自然语言转命令的触发方式与交互（快捷键 vs 前缀），需要真实试用后定。
- 输出捕获方案（OSC 133 vs PTY）。
- 多 Shell adapter 的抽象边界——等第二个 Shell 真实落地时再抽。