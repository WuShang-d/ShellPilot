# 实验记录：Zsh ZLE 异步内联建议可行性

- 日期：2026-12-11
- 环境：macOS 26.7 (arm64), zsh 5.9, Go 1.26.4
- 目的：在写任何产品代码之前，用真实交互 PTY 验证「daemon 异步返回 → 建议出现在光标后 → 不阻塞输入」这条链路是否成立。

本文件记录的是一次**黑盒实验**，不是最终设计。结论会进入 MVP 设计；失败的路径也保留，避免以后重复踩坑。

## 结论摘要

| 机制 | 结论 | 说明 |
|---|---|---|
| `POSTDISPLAY` 显示光标后灰字 | ✅ 可行 | 在 `zle-line-pre-redraw` 里设置，或从 fd 回调里设置后重绘 |
| 无按键时异步刷新屏幕 | ✅ 可行 | 必须用 `zle -F -w`（widget 处理器）+ `zle reset-prompt` |
| `zle -F`（非 widget）处理器自动重绘 | ❌ 不可行 | 处理器返回后屏幕不更新；`zle -R` / `zle reset-prompt` 均不可靠 |
| `zsocket`（`zsh/net/socket`）可用 | ✅ 可行 | stock macOS zsh 自带该模块 |
| 回调中读取 `$BUFFER` 得到当前行 | ❌ 不可行 | fd 处理器里 `$BUFFER` 为空，须自行缓存最新 buffer |
| `read -t 0` 探测可读 | ⚠️ 陷阱 | 在 zsh 里它只返回状态、**不读内容**，不能用来读回复 |
| 陈旧结果丢弃 | ✅ 需显式实现 | 以「请求时的 buffer 快照 == 渲染时 buffer」判定 |
| 请求取消 | ✅ 需显式实现 | 新请求到来时关闭旧 fd 并移除处理器 |

## 实验方法与关键观察

实验用 Python `pty.fork()` 启动真实交互式 `/bin/zsh -i`，把按键字节写入伪终端，再读取终端回显的原始字节流，从而看到最终屏幕内容——而不是只看 shell 内部变量。

### 1. 模块可用性

```
OK   zsh/net/socket
OK   zsh/zpty
OK   zsh/datetime
OK   zsh/system
```

stock macOS zsh 无需额外安装即可使用 Unix socket。

### 2. 静态 `POSTDISPLAY` 正常

`zle-line-pre-redraw` 里设置 `POSTDISPLAY=" [SYNC-STATIC-SUGGESTION]"`，屏幕回显中建议随每次按键出现。证明渲染通道本身没问题。

### 3. 异步回调的三个失败模式

依次尝试过下列写法，均**不能在用户停顿时**把建议刷到屏幕上：

- 非 widget 的 `zle -F fd handler`，处理器里设置 `POSTDISPLAY` → 处理器执行了、变量也设置了，但屏幕不重绘。
- 同上再调 `zle -R` → 屏幕无变化。
- 同上再调 `zle reset-prompt` → 触发了一次完整重绘，但 `POSTDISPLAY` 未被画入（重绘发生在新一轮 zle 调用开始前，特殊参数在那时被重置）。

用调试日志确认了一个反直觉的事实：`zle -F` 回调触发后，`zle-line-pre-redraw` **不会再被调用**。所以「只记录状态、等下一次 pre-redraw 渲染」的写法在用户停顿时同样无效。

### 4. 渲染逻辑本身是对的

在建议到达后、人为补按一次 Right Arrow（触发一次正常 widget 循环），屏幕上立即出现：

```
... % git st status --short # daemon saw: git st
```

说明问题只在「无按键刷新」，不在渲染。

### 5. 决定性方案：`zle -F -w` + `zle reset-prompt`

把处理器注册为 **widget 处理器**（`zle -F -w fd handler`，并 `zle -N handler`），在处理器内设置 `POSTDISPLAY` 后调用 `zle reset-prompt`。用户完全不按键、空闲 1 秒后，屏幕原始字节为：

```
... % git st status --short # daemon saw: git st\x1b[K\x1b[A\x1b[44C
```

建议已自动出现在光标后。这是 MVP 采用的核心机制。

## 后续集成阶段发现的两个真实陷阱

核心机制验证通过后，用真实 adapter（daemon + CLI + `zsh -i`）做端到端测试时，又踩到两个导致「建议永远出不来 / 无限重绘卡死」的坑。记录在此，因为它们比机制本身更容易埋雷：

### 陷阱 A：handler 里 read→移除→关闭的顺序不能错

在 `zle -F -w` 的 widget 处理器里，fd 是进程替换（`< <(...)`）的读端。如果先 `zle -F` / 关闭、后 `read`，zle 会持续把该 fd 报告为可读并**反复调用处理器**（实测一次输入触发 2000+ 次调用），形成忙循环，建议永远读不到。正确顺序固定为：

```zsh
IFS='' read -rd '' -u $fd suggestion 2>/dev/null   # 1. 先读干净
zle -F "$fd" 2>/dev/null                            # 2. 再移除处理器
exec {fd}<&- 2>/dev/null                            # 3. 最后关闭 fd
```

### 陷阱 B：停手后不会收敛

用户快速打字时，请求是为旧 buffer 发起的；回复到达时 buffer 已变，按陈旧规则被丢弃。但 `zle-line-pre-redraw` 只在按键时触发，停手后没有任何东西会补发请求，于是**停手后屏幕上永远是空的**。修复：在 handler 里，若发现当前 buffer 已不同于请求时的 buffer，主动再发一次请求（此时旧 fd 已按陷阱 A 的顺序关闭，再请求不会循环）。这样停手后会收敛到当前 buffer 的建议。此逻辑必须放在「读→移除→关闭」之后、`zle reset-prompt` 之前。

## 后续补测：着色、RPROMPT、hook 安全

在 adapter 打磨阶段又处理了三点（均已实测）：

- **灰字上色**：POSTDISPLAY 本身没有颜色。zsh 也没有 `zle_highlight` 的 `autosuggest` context（设了不报错但无效）。正确做法是 `region_highlight` 在 `#BUFFER` 之后追加 `fg=8`。区间必须带 `memo=shellpilot` 以便（zsh 5.9+）与 zsh-syntax-highlighting 共存，并在每次渲染前先清掉自己那条，避免清空建议后留下过期色块。
- **RPROMPT**：POSTDISPLAY 不感知 RPROMPT，过长会压掉右提示符。渲染时按 `COLUMNS - #BUFFER - #RPROMPT - 1` 截断，放不下就截尾加省略号。
- **hook 安全**：`preexec`/`precmd` 里必须 `emulate -L zsh`、先 `local exit=$?`，并始终 `return 0`，否则一个错误会悄悄跳过用户其他插件的钩子。

## 对 MVP 设计的直接约束

1. **Adapter 用 `zle -F -w` widget 处理器**，不是普通函数处理器。这是「无需按键自动刷新」的前提。
2. **fd 处理器里不能读 `$BUFFER`**：handler 运行在低层，ZLE 缓冲区不可读。在 `zle-line-pre-redraw` 中把 `BUFFER` 缓存到脚本变量，handler 用缓存值做陈旧判定。
3. **陈旧判定是「快照相等」**：请求时记录 `SUGG_FOR=$BUFFER`；渲染时只有 `BUFFER == SUGG_FOR` 才显示，否则丢弃。这是防止「旧预测覆盖新输入」的最简单可靠手段。
4. **handler 内顺序固定**：read 到 EOF → `zle -F` 移除 → 关闭 fd（陷阱 A）。
5. **停手收敛**：handler 读完后，若 buffer 已变，补发一次请求（陷阱 B）。
6. **请求取消**：每次发起新请求前，关闭上一请求的 fd 并 `zle -F` 移除处理器。
7. **协议必须能判定消息结束**：实验里用「读一行」；生产协议应用长度前缀或换行 + 明确关闭，避免分片读。
8. **不要用 `read -t 0` 读回复**：它只探测可读性，不消费数据。
9. **渲染要能清空**：buffer 为空、输入变化、daemon 无建议时，必须把 `POSTDISPLAY` 清空，否则会留下过期灰字。

## 仍未验证 / 留给下一阶段

- 与 zsh-syntax-highlighting、oh-my-zsh、vi 模式的叠加（本实验用 `zsh -f` 干净环境）。
- 从 widget 处理器里发起网络 I/O 的延迟预算（实验是本地 socket + 0.35s 模拟延迟；真实 LLM 首字延迟更高，需要 debounce + 超时取消）。
- 接受键（Right Arrow 到行尾接受、其它位置正常移动）与 fzf 等键位冲突。
- 终端输出捕获（本实验未涉及；MVP 默认不捕获，见架构文档）。

## 实验脚本

本记录的实验脚本是临时验证工具，未纳入仓库。复现要点：`pty.fork()` + `ZDOTDIR` 指向只含 `.zshrc` 的临时目录 + 一个返回固定延迟响应的本地 Unix socket 服务；读取终端原始字节流判断屏幕内容。
