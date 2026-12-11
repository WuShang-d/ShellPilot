# Zsh ZLE 深度验证（第三方独立复核）

> 调研时点：2026-12-11。在真实 pty 下跑了 16 组最小实验（Python `pty.fork` 驱动），并对照 zsh 5.9 源码（`Src/Zle/zle_main.c`、`zle_thingy.c`、`Src/utils.c`）。标注【实验】的是实测，其余为源码/文档结论；UNVERIFIED 处已注明。
>
> 本文档是对 `zle-feasibility-experiment.md` 的独立复核与补充。本项目自己的实测结论与之一致（非 widget handler 不重绘、`-w` 可重绘等），这里补充它没有覆盖的细节。

## 1. POSTDISPLAY

- 只读展示区，不进入 BUFFER，不参与接受行内容；只在**行尾之后**显示（光标在行中时仍显示在整行末尾）。
- **每次新的 zle 调用重置，但同一行内后续按键不重置**——所以必须在 buffer 变化时主动清空，否则旧建议会「粘」在行尾。本项目 `_shellpilot_render` 每次先 `POSTDISPLAY=""` 正是为此。
- **没有 `autosuggest` 这个 `zle_highlight` context**（设了无效）。灰字必须用 `region_highlight`。本项目已改为 `region_highlight` + `memo=shellpilot`。
- 长建议不感知 RPROMPT，会压掉右提示符；本项目按剩余列宽截断。
- 跨命令：回车执行后若 fd 仍挂着，迟到数据会在下一条命令执行期间被消费，此时 BUFFER 为空、CURSOR 为空。本项目在 accept 时 `_shellpilot_cancel`，并在协议层用 buffer 快照丢弃 stale。

## 2. 异步送达方式

- **非 widget handler（`zle -F fd fn`）设 POSTDISPLAY 后 `zle -R` 不重绘**【实验】——与本项目实测完全一致。
- 可行方式二选一：非 widget handler 里 `zle <widget> --` 委托给真 widget（zsh-autosuggestions 的做法）；或 `zle -F -w fd widget`（本项目采用）。
- `zle -F` 只在 ZLE 活动时 poll；命令执行期间 fd 不被 poll。所以 stale 丢弃要靠协议层序号/快照，不能靠关 fd 时机。

## 3. 通信读法（重要坑）

- `zsocket` 在 stock macOS zsh 5.9 可用；`zsh/system`、`zpty`、`zselect`、`datetime` 全在。
- **`read -r -u $fd` 是行读，`-t` 不防「半行阻塞」**【实验】：服务器先发半行，`read -t 0.5` 阻塞了 3 秒。zle handler 里无保护 `read` 会冻结整个 ZLE。
- 正确读法：`sysread`（立即返回任意可得字节）+ 协议用长度前缀或换行定界、累积到完整帧。本项目的 CLI 用「读一行、连接随请求结束关闭」，风险可控，但未来做常驻 fd 时应改用 `sysread` 累积帧。
- 延迟：本地 Unix socket connect+close 200 次共约 1ms；进程替换 fork ≈0.3ms/次。所以**每按键一个轻量 fork 可接受，每按键起一个 Go 二进制不可接受**（数十 ms）。本项目用「进程替换起一个轻量客户端 + 常驻 Go daemon」。

## 4. 生命周期钩子

- `preexec` `$1`=用户键入原文；`precmd` 里 hook 以「same initial value of `$?`」执行，但要先 `local exit=$?` 再干别的。
- **hook 返回非 0 不会中断链，但函数体内出错会**。所以 ShellPilot 的 hook 必须 `emulate -L zsh`、吞错、`return 0`（已改）。
- `add-zsh-hook` 只 append，顺序等于 source 顺序；无协作机制。kitty 等项目会检测并把自己的 hook 挪到末尾——说明插件间兼容只能靠约定。

## 5. 接受键

- zsh-autosuggestions 的做法是「包装而非占键」：把 `forward-char`/`end-of-line` 等列入 ACCEPT_WIDGETS，widget 内先判「光标在末尾且有建议」才接受，否则透传原 widget。
- 本项目显式 `bindkey '^F'` 与 Right arrow（`^[[C`，含 viins），方向键在行尾本来是无操作，覆盖安全。
- **与 zsh-syntax-highlighting 共存**：5.9+ 才保留他人的 `region_highlight`；本项目给区间打 `memo=shellpilot`。
- **已知 stale 问题**（autosuggestions #862）：按键成组到达时可能接受旧建议。本项目在 accept 前校验 `$_SHELLPILOT_CUR == $_SHELLPILOT_FOR`，从源头避免。

## 6. 输出捕获

与 `docs/DECISIONS.md` D5 一致：纯 zsh hook 拿不到上一条命令输出。OSC 133/633 只是「边界标记」，iTerm2/WezTerm/Ghostty/kitty 支持，但终端不会把内容回传给 shell。MVP 不捕获，保留接口。

## 7. 与同类插件共存（本项目的重要待办）

zsh-autosuggestions 与 zsh-autocomplete 都包装 widget 并写 POSTDISPLAY。若 ShellPilot 也写 POSTDISPLAY，三方叠加的行为取决于 source 顺序，且有真实 issue（autosuggestions #751/#726）。**建议**：检测到 `$POSTDISPLAY` 非空或 `autosuggest-*` widget 存在时，ShellPilot 自动禁用自身内联建议（降级为状态行或静默）。这是 MVP 之后应处理的兼容项，尚未实现。

## 判定汇总

| 环节 | 判定 |
|---|---|
| 灰字展示（POSTDISPLAY + region_highlight） | FEASIBLE-WITH-CAVEATS（行尾限制、需自管清空、插件冲突需检测） |
| 异步送达（`-w` widget + reset-prompt） | FEASIBLE（已验证） |
| 通信（zsocket / 进程替换 + 常驻 daemon） | FEASIBLE（长连接需 sysread 定界） |
| 生命周期（add-zsh-hook） | FEASIBLE（hook 必须吞错） |
| 接受键 | FEASIBLE（包装或显式 bind） |
| 输出捕获 | 纯 zsh 不可行；MVP 不做 |

## 与 zsh-autosuggestions 的关键差异（本项目需自建的部分）

autosuggestions **没有时间 debounce**，靠「取消在途请求 + 有排队按键就跳过 + buffer 长度上限」；zsh-autocomplete 才有 50ms delay + `zselect` 超时。LLM 延迟远大于本地取词，本项目应在 adapter 加「仅当 `PENDING==0 && KEYS_QUEUED_COUNT==0` 才发请求」，必要时 `zselect -t` 做 ~150ms 静默防抖。当前 MVP 用「快照比对 + 到达即请求」已能收敛，但防抖是下一步该补的。

## 来源

- ZLE 手册（POSTDISPLAY、`zle -F`、region_highlight、`zle -R`）；zsh 5.9 源码 `Src/Zle/zle_main.c`（watch_fds）、`zle_thingy.c`、`Src/utils.c`（callhookfunc）
- zsh/net/socket（zsocket）、zsh/system（sysread）
- zsh-autosuggestions `src/async.zsh`、`src/widgets.zsh`、`src/bind.zsh`、`src/config.zsh`、issues #751/#726/#862
- zsh-autocomplete `Functions/Init/.autocomplete__async`；zsh-syntax-highlighting 的 memo 机制
- Atuin `atuin.zsh`；VS Code `shellIntegration-rc.zsh`；kitty/Ghostty 集成脚本
- OSC 133 语义提示规范（Per Bothner）；iTerm2 / WezTerm 文档