# ROADMAP

Phased plan. Each phase solves one real problem and has acceptance criteria
that can be checked, not just declared. Later phases are directions, not
commitments — they change once real usage teaches us something.

The guiding rule: **the vision is large, but each version must solve a narrow,
verifiable problem.** Do not build phase N+2 because phase N+1 looks easy on
paper.

---

## Phase 0 — Foundation (this scaffold)

**Problem:** We need a runnable skeleton and a verified core mechanism before
investing in prediction quality, so we do not build on assumptions that turn out
false.

**Delivered:**

- Go core daemon (`shellpilotd`) + client (`shellpilot`) over a Unix socket,
  one JSON line per connection.
- Prediction engine with the layering contract: rules first, provider second,
  silence on any failure.
- OpenAI-compatible provider behind a one-method interface; runs with no model.
- Zsh adapter that renders inline gray suggestions (region_highlight, RPROMPT-
  aware) with no keypress, accepts with `Ctrl-F`/Right arrow, toggles with
  `Ctrl-X Ctrl-S`, and drops stale replies.
- Verified in a real PTY (`scripts/pty-smoke.py`) and against a mock model
  (`scripts/mock-provider-smoke.py`).
- Docs: README, AGENTS, this roadmap, decisions, three research notes.

**Acceptance criteria:** `go test ./...` passes; binaries build; a real Zsh
session shows a rule-based suggestion for `git` while paused; killing the daemon
leaves the shell fully usable.

**Explicitly not done:** prediction quality, error understanding, output
capture, multiple shells, persistence. **Known gap:** coexistence with
zsh-autosuggestions / zsh-autocomplete is not handled yet (all three write
`POSTDISPLAY`); this must be resolved before recommending ShellPilot broadly.

---

## Phase 1 — A suggestion you would actually keep

**Problem:** The scaffold proves the plumbing, not that the suggestions are
*good*. The single most important question for this project is whether the next
command it guesses is right often enough to be useful. Nothing else matters
until this is answered with real usage.

**Current status (2026-12-11):** the measurable plumbing is implemented and
verified: structured JSON context, bounded project markers, opt-in filtered
recent commands, 150ms cancelable debounce, and opt-in aggregate-only feedback.
The phase remains **in progress** until a week of real use supplies acceptance
and latency data. No new local rules will be added before that evidence exists.

**Work:**

- Improve the model prompt and context (cwd, project type signals, recent
  commands, last exit) so predictions are grounded, not generic.
- Add a small set of high-precision local rules found from real usage — not
  speculative ones. Every rule must be justified by observed frequency.
- Tune latency: debounce, cancel aggressively, keep the pause-to-suggestion gap
  short enough to be usable.
- Instrument (locally, opt-in): how often a suggestion is accepted vs. ignored,
  and how long it takes. This is how we learn, without sending data anywhere.

**Acceptance criteria:**

- Over a week of personal use, the suggest-accept rate on pauses is high enough
  that the user does not find it annoying (define the number from the data, then
  hold it).
- Median pause-to-suggestion latency is under a second for rule hits and under a
  few seconds for model hits.
- No case where a suggestion blocks input or shows a stale line.

**Kill criterion:** if, after honest use, this assistant's suggestions are
ignored far more than accepted, the premise is wrong and the project should say
so — not pile on features.

---

## Phase 2 — Understand the failure, then the task

**Problem:** A common high-value moment is right after a command fails. A
suggestion that reads the failure and proposes the fix is worth more than
guessing ahead.

**Work (in order, each gated on the one before):**

1. Reliable exit-status and last-command context is already captured; use it to
   offer fixes for a narrow, well-understood set of failures (e.g. no-upstream,
   missing command).
2. Evaluate output capture honestly: OSC 133/633 where the terminal supports it,
   vs. a PTY layer. Only adopt one if it is reliable across the user's real
   terminals and does not compromise input latency.
3. "What is this session doing?" — a lightweight session/task summary the user
   can ask for, opt-in.

**Acceptance criteria:** error-recovery suggestions are correct for the cases
they claim to handle; output capture, if adopted, adds no measurable input
latency and can be turned off completely.

---

## Phase 3 — Natural language to command

**Problem:** "what's using port 8080" should become `lsof -i :8080`, tailored to
the real shell/OS/tools, reviewable before running.

**Work:**

- A deliberate trigger (keybinding or explicit prefix), never silent.
- Show the command for review/edit; execution stays the user's action.
- Generate for the actual environment, not a generic answer.

**Acceptance criteria:** on a set of realistic tasks, the generated commands are
correct and safe often enough to trust with review; the trigger never fires
unintentionally.

---

## Phase 4 — A second shell, for real

**Problem:** "Cross-shell" is a claim until a second shell works. The second
adapter is where we learn what actually belongs in the core and what is
irreducibly per-shell.

**Work:**

- Pick the shell whose UX can be made closest to Zsh's (candidates and their
  limits are recorded in `docs/research/`).
- Extract shared logic into `internal/` only where the second adapter proves it
  is shared. Do not pre-abstract now.
- Ship a documented degradation for what the second shell cannot do inline.

**Acceptance criteria:** the second shell offers suggestions through the same
core with no fork of the engine; its UX ceiling and degradations are documented.

---

## Later / candidate directions (not commitments)

These are exploration space. Each must pass the feature gate in
[AGENTS.md](AGENTS.md) before any work starts.

- Workflow / sequence learning (local, no LLM) for "what comes after this".
- Long-term memory, with explicit user control over what is stored.
- Agent mode: user-authorized multi-step execution with verification and
  recovery — deliberately *not* an early goal.
- MCP integration.
- Cross-session context, opt-in.

## Explicit non-goals for now

- Being a general chat assistant.
- Replacing the shell's completion or history.
- GUI.
- Model training.
- Auto-executing anything without explicit user action.