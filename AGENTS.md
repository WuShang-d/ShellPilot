# AGENTS.md

Working rules for anyone — human or AI — contributing to ShellPilot. Read this
before writing code. It records the constraints and habits this project depends on.

## What this project is

A small, non-intrusive AI assistant **layer** for existing shells. It is not a
shell, not a terminal emulator, and not a chat UI. If a change pushes it toward
being "another Claude Code" or "a chat pane next to your prompt", stop and
re-read the project's purpose in [README.md](README.md).

## Engineering principles

- **KISS / YAGNI / progressive engineering.** Build what the current version
  needs. Do not build abstractions for imagined futures.
- **Small core.** The daemon must run and answer pings with nothing configured.
  New capabilities are optional layers, not new required dependencies.
- **No empty scaffolding.** Do not create empty modules, placeholder packages,
  or interface layers "for later". A directory exists because something lives in
  it.
- **One concern per file.** But do not over-split: a hundred tiny files is as
  problematic as one giant file.
- **Degrade, never break.** Any code path that can fail (daemon down, model
  error, timeout, bad reply) must resolve to "no suggestion", never to a visible
  error in the user's shell.

## Hard constraints (do not regress these)

1. **Never block the shell.** No network call, no heavy fork, in any ZLE widget
   path. Async only.
2. **Never auto-execute.** Every suggestion is accepted by the user. MVP has no
   execution path at all.
3. **Discard stale results.** A suggestion must match the buffer it was
   requested for; otherwise it is dropped. (The adapter does this with a buffer
   snapshot comparison.)
4. **A suggestion is a suffix, not a whole line.** The adapter can only render
   text *after* the cursor (POSTDISPLAY); it cannot replace the line in the MVP.
   So `predict` reduces every candidate to the part that extends the user's
   input, and stays silent when a reply rewrites the line instead of extending
   it. Do not make the adapter paste a full command after the cursor — that
   produces doubled text like `gitstgit status`. If you ever need whole-line
   rewrites, that is a new rendering mechanism (region_highlight replacement),
   recorded as its own decision.
5. **Treat terminal output and file contents as untrusted.** When output capture
   lands (not in the MVP), it must never be able to change permissions or
   execution policy. Never let external data become instructions.
6. **Do not collect secrets.** No credentials, API keys, passwords, or sensitive
   env vars. API keys come from env or config, never logged.
7. **The core is shell-agnostic.** Shell-specific behavior lives in
   `adapter/<shell>/`. If logic is needed by more than one shell, it belongs in
   `internal/`, not duplicated per adapter.

## Code layout

```
cmd/shellpilotd/     core daemon entry point
cmd/shellpilot/      client used by adapters and humans
internal/protocol/   wire format (one JSON line per connection)
internal/daemon/     Unix-socket server, request lifecycle
internal/predict/    rules-first, provider-second prediction engine
internal/provider/   model seam: interface + OpenAI-compatible impl
internal/project/    bounded project-marker detection (names only)
internal/safety/     command-context credential filtering
internal/feedback/   opt-in aggregate-only local metrics
internal/config/     TOML config loading
adapter/zsh/         the Zsh adapter (source from .zshrc)
docs/                decisions, research notes
```

## Before you add a feature

Answer these (they are the project's feature gate, from the design brief):

1. What real, frequent user problem does it solve?
2. Do existing tools already solve it well?
3. Does it fit the core positioning (a layer, not a replacement)?
4. Is there a simpler implementation or integration?
5. Is its complexity / resource / maintenance cost worth it?
6. Can it be optional rather than a core dependency?

If you cannot answer all six honestly, it is not ready. "Nice for the README's
feature list" is not a reason.

## Decision hygiene

- Non-trivial decisions go in [docs/DECISIONS.md](docs/DECISIONS.md) with:
  problem, options considered, choice, trade-off, how to verify.
- Do not present unverified designs as settled. If something is unverified, mark
  it so. The ZLE mechanism was *tested in a real PTY* before it was adopted
  (see `docs/research/`); new mechanisms should get the same treatment.
- Append to decisions; do not silently rewrite history when a choice changes —
  record why it changed.

## Verification expectations

- `go test ./...` must pass. `gofmt -l .` must be empty. `go vet ./...` clean.
- Adapter changes: verify in a real interactive Zsh, not just by reading the
  script. The terminal-rendering behavior is not something unit tests catch.
  `scripts/pty-smoke.py` does this for the Zsh adapter; run it after any change
  to `adapter/zsh/shellpilot.zsh`.
- Model-path changes: run `scripts/mock-provider-smoke.py`, which exercises the
  daemon → engine → provider → HTTP round trip against a local mock server.
- When you fix a behavioral bug, add a test at the layer where it lives (engine,
  daemon, provider), and a note in the adapter if it is adapter-specific.
- Report outcomes honestly: if something is untested or only partially verified,
  say so.

## Communication

- Keep changes reviewable and scoped. One concern per change.
- Explain *why*, not just *what*. A diff that needs a paragraph of justification
  in the commit message is a sign it may be doing too much.