# ShellPilot

A cross-shell, context-aware AI assistant layer for your existing terminal.

ShellPilot is **not** a new shell, **not** a new terminal emulator, and **not** a
chatbot bolted onto your prompt. It is a small, non-intrusive layer that works
*inside* the shell, terminal, and workflow you already use. It suggests the next
command as inline gray text, learns what your current session is doing, and
stays silent when it has nothing confident to say.

> Status: **early MVP scaffold**. macOS + Zsh only. The full pipeline (daemon,
> provider, Zsh adapter, inline suggestion) runs end to end; the prediction
> quality and feature set are intentionally minimal. See [ROADMAP.md](ROADMAP.md).

## Why

Shell autosuggestion today is mostly history matching: it can only repeat what
you typed before. It cannot understand your working directory, your project, your
Git state, your last command's exit status, or what you are trying to do. And a
chat assistant in a side pane does not fit the terminal, where the bottleneck is
keystrokes.

ShellPilot aims for **proactive, fast, non-blocking** help that fits the terminal
it already lives in — combining local prediction with a language model, and
showing nothing at all when neither is sure.

## What it looks like

While you type and pause, a gray suggestion appears after the cursor. Press
`Ctrl-F` (or `End`) at end of line to accept it, or just keep typing to ignore
it. Nothing is ever executed for you.

```
~ % git status          <- you typed "git"; "status" is the gray suggestion
~ % git push            <- after this fails with "no upstream branch",
                         <- a suggestion may appear telling you the fix
```

## Design principles

- **Small core, optional capabilities.** The core runs and answers pings even
  with no model configured. Features are added only when their value is shown.
- **Suggest, not interrupt.** Suggestions are opt-in to accept and always
  ignorable. The system is allowed to say nothing.
- **Invisible by default.** No new UI. It lives in the prompt line you already
  have.
- **Composition over duplication.** It calls the daemon; it does not reimplement
  your shell's completion, history, or prompt.
- **Degrade to a plain shell.** No daemon, no network, no model, a crash — any
  of these means "no suggestion", never a broken terminal.

## Architecture

```
 Zsh adapter (shellpilot.zsh)          one JSON line per request
        │  zle -F -w widget  ─────────►  ┌──────────────┐
        │                                │ Unix socket  │
        │  ◄──────── POSTDISPLAY ──────  │ shellpilotd  │
                                         └──────┬───────┘
                                                │
                                predict.Engine  │  (rules first,
                                                │   then provider)
                                                ▼
                                     provider.OpenAIChat
                                     (any OpenAI-compatible API)
```

- **`shellpilotd`** — the core. A Unix-socket server that answers `ping` and
  `predict`. Holds the prediction engine and the model provider. Started once,
  answers many adapters.
- **`shellpilot`** — a tiny client the adapter shells out to (also handy for
  debugging). One request, one response, exit.
- **`adapter/zsh/shellpilot.zsh`** — the Zsh side. Captures the buffer, asks the
  daemon, and renders the reply as inline gray text with no keypress required.

The two most load-bearing design choices:

1. **Prediction is layered.** Local rules answer high-frequency, unambiguous
   cases instantly. Only when rules can't answer does the model get called. The
   shell never waits on the network to keep typing.
2. **Async without a blocking call.** The Zsh adapter registers a `zle -F -w`
   *widget* handler and calls `zle reset-prompt`, so a reply that arrives while
   you are paused appears immediately. This exact mechanism was verified in a
   real PTY before any product code was written — see
   [docs/research/zle-feasibility-experiment.md](docs/research/zle-feasibility-experiment.md).

## Requirements

- macOS with Zsh (developed against zsh 5.9; stock macOS Zsh is fine)
- Go 1.26+ to build from source

## Build and run

```bash
go build -o bin/shellpilot ./cmd/shellpilot
go build -o bin/shellpilotd ./cmd/shellpilotd
```

Start the daemon (runs in the foreground for now):

```bash
./bin/shellpilotd
```

Without configuration it has **no model attached**: it answers pings and
silently offers no suggestions. To enable model-backed prediction, create
`~/Library/Application Support/shellpilot/config.toml` on macOS (or
`~/.config/shellpilot/config.toml` on Linux):

```toml
[provider]
type = "openai"                          # any OpenAI-compatible endpoint
base_url = "https://api.openai.com/v1"
model = "gpt-4o-mini"
# Optional for thinking models / compatible servers (e.g. local Ollama Gemma):
# reasoning_effort = "none"
# Recent commands may contain sensitive data, so remote sending is opt-in:
include_recent_commands = false
# Prefer not to store the key in the file; set it in the environment instead:
# export SHELLPILOT_API_KEY=...

[feedback]
# Local aggregate counts only; disabled by default. No commands/cwd/prompts are stored.
enabled = false
# path = "/custom/path/feedback.json" # optional
```

The API key can also come from `SHELLPILOT_API_KEY`, which overrides the file.
Point `base_url` at a local server (Ollama, LM Studio, vLLM) for fully local use.
Project context is bounded to marker names in the current directory (`go.mod`,
`package.json`, `.git`, etc.); ShellPilot does not read those files. If recent
commands are enabled, common credential-shaped commands are dropped before the
provider call, but this is a conservative filter, not a DLP guarantee.

Then enable the adapter by adding this to `~/.zshrc`:

```zsh
export SHELLPILOT_BIN=/path/to/ShellPilot/bin/shellpilot
source /path/to/ShellPilot/adapter/zsh/shellpilot.zsh
```

Keys: `Ctrl-F` or `Right arrow` accepts a suggestion at end of line; `Ctrl-X
Ctrl-S` toggles suggestions on/off. Input is debounced for 150ms by default;
set `SHELLPILOT_DEBOUNCE_SECONDS` before sourcing the adapter to tune it.

When local feedback is enabled, inspect it with:

```bash
./bin/shellpilot --stats
```

Acceptance rate uses only suggestions that the adapter explicitly resolved as
accepted or ignored; no-data latency is reported as `n/a`, not as zero.

## What the MVP does and does not do

**Does** (today):

- Capture cwd, current buffer, last command/exit status, current-session recent
  commands, and bounded project marker names.
- Send structured JSON context with explicit untrusted-data boundaries; recent
  commands are remote-provider opt-in and credential-shaped entries are dropped.
- Layer a local rule (`git` → `status`) with an LLM provider behind it.
- Debounce typing bursts before starting the client, then show inline gray
  suggestions (colored via `region_highlight`, truncated for `RPROMPT`) with no
  keypress; accept/ignore and cancel stale requests.
- Optionally keep aggregate-only local acceptance and latency feedback.
- Run fully with no model configured, and degrade to a plain shell on any error.

**Known limitation:** enabling ShellPilot alongside another inline-suggestion
plugin (zsh-autosuggestions, zsh-autocomplete) is not yet safe — all three write
`POSTDISPLAY` and wrap widgets, and which wins depends on load order. Don't run
them together yet.

**Verified so far:** unit tests for config, project/safety filters, feedback,
engine, daemon, and provider; the context/model/feedback round-trip through a
mock OpenAI-compatible server
(`scripts/mock-provider-smoke.py`); and the Zsh adapter end to end in a real PTY
(`scripts/pty-smoke.py`) — a paused line gets a suggestion with no keypress,
rapid typing then pausing converges, and `Ctrl-F` inserts the suggestion.
**Not yet verified:** a real hosted model in an interactive session, and
interaction with zsh-syntax-highlighting / oh-my-zsh / vi mode (all tests used a
clean environment). Treat the scaffold as plumbing that works, not as a feature
that has been battle-tested.

**Does not** (yet — deliberately):

- Multiple shells, Windows, or terminal-specific integrations.
- Capturing terminal output (error understanding from output).
- Long-term memory, workflow learning, agent mode, MCP, auto-execution.
- A GUI, model routing, or self-hosted model training.

See [ROADMAP.md](ROADMAP.md) for the phased plan and acceptance criteria.

## Documentation

- [ROADMAP.md](ROADMAP.md) — phases, acceptance criteria, current boundaries
- [docs/DECISIONS.md](docs/DECISIONS.md) — design decisions and their rationale
- [docs/research/zle-feasibility-experiment.md](docs/research/zle-feasibility-experiment.md)
  — first-hand verification of the Zsh async inline mechanism, including the
  two bugs that only a real PTY exposed
- [docs/research/open-source-survey.md](docs/research/open-source-survey.md)
  — what zsh-autosuggestions, Atuin, Carapace, thefuck, Warp and others teach,
  and under which licenses
- [docs/research/cross-shell-analysis.md](docs/research/cross-shell-analysis.md)
  — what each of zsh/bash/fish/powershell can actually do inline, and where the
  core/adapter line falls
- [docs/research/zsh-zle-deep-dive.md](docs/research/zsh-zle-deep-dive.md)
  — independent re-verification of the ZLE mechanism, plus the gotchas
  (half-line read blocking, plugin coexistence, RPROMPT) that matter later
- [AGENTS.md](AGENTS.md) — working rules for contributors (human or AI)

## License

Not chosen yet. Until a license is added, treat this as all-rights-reserved.
