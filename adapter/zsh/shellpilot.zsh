# ShellPilot Zsh adapter.
#
# Source this from ~/.zshrc:
#
#     source /path/to/ShellPilot/adapter/zsh/shellpilot.zsh
#
# It shows an inline gray suggestion after the cursor (like fish or
# zsh-autosuggestions). Accept it with Ctrl-F / Right-arrow at end of line; keep
# typing to ignore it. Nothing is ever executed automatically.
#
# Design notes (see docs/research/zle-feasibility-experiment.md):
#  - Suggestions refresh while you pause, with no keypress, because the fd
#    handler is a ZLE *widget* (`zle -F -w`) and calls `zle reset-prompt`.
#  - The handler cannot read $BUFFER, so the latest buffer is cached in
#    _SHELLPILOT_CUR during zle-line-pre-redraw.
#  - A reply is shown only if the cached buffer still equals the buffer the
#    request was made for; otherwise it is a stale prediction and is dropped.
#  - Any daemon/CLI failure just means no suggestion; the shell is unaffected.

[[ -o interactive ]] || return 0

zmodload zsh/zle 2>/dev/null || return 0

typeset -g _SHELLPILOT_BIN="${SHELLPILOT_BIN:-shellpilot}"
typeset -g _SHELLPILOT_SUGGESTION=""
typeset -g _SHELLPILOT_FOR=""      # buffer the pending/current suggestion is for
typeset -g _SHELLPILOT_CUR=""      # latest buffer seen in pre-redraw
typeset -g _SHELLPILOT_FD=""       # fd of the in-flight request, if any
typeset -g _SHELLPILOT_LAST_CMD=""
typeset -g _SHELLPILOT_LAST_EXIT=0
typeset -g _SHELLPILOT_ENABLED=1

# ---- context capture -------------------------------------------------------

# Hooks run inside the user's shell, so each must be side-effect free on
# failure: emulate -L zsh and always return 0, or a mistake here would skip the
# user's other precmd/preexec hooks.
_shellpilot_preexec() {
  emulate -L zsh
  _SHELLPILOT_LAST_CMD="$1"
  return 0
}
_shellpilot_precmd() {
  emulate -L zsh
  local exit_status=$?     # capture first: any command below clobbers $?
  _SHELLPILOT_LAST_EXIT=$exit_status
  return 0
}
autoload -Uz add-zsh-hook 2>/dev/null && {
  add-zsh-hook preexec _shellpilot_preexec
  add-zsh-hook precmd _shellpilot_precmd
}

# ---- rendering -------------------------------------------------------------

# _shellpilot_render sets POSTDISPLAY to the current suggestion (or clears it)
# and paints it gray. Two things POSTDISPLAY does not do for us:
#  - It has no colour. Grey is applied through region_highlight over the range
#    after BUFFER, tagged memo=shellpilot so zsh-syntax-highlighting (5.9+) can
#    keep our entry while clearing its own.
#  - It ignores RPROMPT, so a long suggestion would paint over the right prompt.
#    Truncate to the columns left over after RPROMPT.
_shellpilot_render() {
  POSTDISPLAY=""
  # Drop our previous highlight entry in every case, so a cleared suggestion
  # leaves no stale colored region behind.
  region_highlight=(${region_highlight:#*memo=shellpilot*})
  [[ -n $_SHELLPILOT_SUGGESTION && $BUFFER == "$_SHELLPILOT_FOR" ]] || return 0

  local text="$_SHELLPILOT_SUGGESTION"
  local rprompt_width=${(m)#RPROMPT}
  local avail=$(( ${COLUMNS:-80} - ${#BUFFER} - rprompt_width - 1 ))
  if (( avail <= 0 )); then
    return 0
  fi
  if (( ${#text} > avail )); then
    if (( avail == 1 )); then
      text="…"
    else
      text="${text[1,avail-1]}…"
    fi
  fi

  POSTDISPLAY="$text"
  local start=$#BUFFER end=$(( $#BUFFER + $#POSTDISPLAY ))
  region_highlight+=("$start $end fg=8 memo=shellpilot")
  return 0
}

# ---- request lifecycle -----------------------------------------------------

_shellpilot_cancel() {
  if [[ -n $_SHELLPILOT_FD ]]; then
    zle -F "$_SHELLPILOT_FD" 2>/dev/null
    exec {_SHELLPILOT_FD}<&- 2>/dev/null
    _SHELLPILOT_FD=""
  fi
}

_shellpilot_request() {
  local buf="$_SHELLPILOT_CUR"
  _shellpilot_cancel
  _SHELLPILOT_FOR="$buf"
  _SHELLPILOT_SUGGESTION=""

  # Fork a subshell that queries the daemon and prints the suggestion. The fd
  # closes when it exits; the widget handler below reads it.
  exec {_SHELLPILOT_FD}< <(
    "$_SHELLPILOT_BIN" \
      --buffer="$buf" \
      --cwd="${PWD:-}" \
      --last="$_SHELLPILOT_LAST_CMD" \
      --exit="$_SHELLPILOT_LAST_EXIT" 2>/dev/null
  )
  zle -F -w "$_SHELLPILOT_FD" _shellpilot_on_reply
}

# Widget handler. $1 is the ready fd. Runs without blocking typing.
#
# Order matters. Read to EOF first, then remove the handler, then close the fd.
# If the fd is detached or closed before it is drained, zle re-reports it as
# ready and calls this handler in a tight loop; the suggestion is then never
# read. This exact order was verified in a real PTY (see
# docs/research/zle-feasibility-experiment.md).
#
# A follow-up request handled in here is what makes a suggestion appear after
# the user stops typing mid-request: pre-redraw alone only fires on keystrokes,
# so nothing would ask again once they pause. It is safe as long as the fd was
# fully drained and closed before the new request is opened.
_shellpilot_on_reply() {
  local fd=$1 suggestion=""
  IFS='' read -rd '' -u $fd suggestion 2>/dev/null
  zle -F "$fd" 2>/dev/null
  exec {fd}<&- 2>/dev/null
  [[ $fd == "$_SHELLPILOT_FD" ]] && _SHELLPILOT_FD=""

  # Show only if the user has not changed the line since we asked.
  if [[ -n $suggestion && $_SHELLPILOT_CUR == "$_SHELLPILOT_FOR" ]]; then
    _SHELLPILOT_SUGGESTION="$suggestion"
  else
    _SHELLPILOT_SUGGESTION=""
  fi
  _shellpilot_render

  # The line moved on while we were waiting: ask again for the current buffer.
  if [[ $_SHELLPILOT_ENABLED -eq 1 && $#_SHELLPILOT_CUR -gt 0 \
        && $_SHELLPILOT_CUR != "$_SHELLPILOT_FOR" && -z $_SHELLPILOT_FD ]]; then
    _shellpilot_request
  fi
  zle reset-prompt
}
zle -N _shellpilot_on_reply

# ---- redraw / render -------------------------------------------------------

_shellpilot_pre_redraw() {
  _SHELLPILOT_CUR="$BUFFER"

  # Empty line: no suggestion, clear any stale one.
  if [[ -z $BUFFER ]]; then
    _SHELLPILOT_SUGGESTION=""
    _SHELLPILOT_FOR=""
    _shellpilot_render
    return
  fi

  # New or changed buffer with no request in flight for it: ask.
  if [[ ( $_SHELLPILOT_ENABLED -eq 1 ) && $BUFFER != "$_SHELLPILOT_FOR" && -z $_SHELLPILOT_FD ]]; then
    _shellpilot_request
  fi

  _shellpilot_render
}
zle -N zle-line-pre-redraw _shellpilot_pre_redraw

# ---- accept / toggle -------------------------------------------------------

_shellpilot_accept() {
  # Decide from our own state, not POSTDISPLAY: zle reset-prompt and the widget
  # invocation cycle make POSTDISPLAY unreliable to read inside a widget. A
  # suggestion exists exactly when _SHELLPILOT_SUGGESTION is set and still
  # belongs to the current buffer.
  if [[ -n $_SHELLPILOT_SUGGESTION && $_SHELLPILOT_CUR == "$_SHELLPILOT_FOR" \
        && $CURSOR -eq $#BUFFER ]]; then
    BUFFER="$BUFFER$_SHELLPILOT_SUGGESTION"
    CURSOR=$#BUFFER
    _SHELLPILOT_SUGGESTION=""
    # The buffer changed by accepting; drop any suggestion tied to the old one
    # so a late reply cannot flash back, and let the next redraw ask anew.
    _shellpilot_cancel
    _SHELLPILOT_FOR="$BUFFER"
    _SHELLPILOT_CUR="$BUFFER"
    # Repaint the whole edited line so the appended text is visible. Plain
    # .redisplay does this without re-running pre-redraw (which would ask for a
    # fresh suggestion for the now-longer line).
    zle .redisplay
  else
    zle .forward-char
  fi
}
zle -N _shellpilot_accept
# Ctrl-F and Right arrow both mean "forward", so overriding them only takes
# effect where a suggestion exists (at end of line); elsewhere they behave as
# before. End is left alone so it keeps its "move to end of line" meaning.
bindkey '^F' _shellpilot_accept 2>/dev/null
bindkey '^[[C' _shellpilot_accept 2>/dev/null
bindkey -M viins '^[[C' _shellpilot_accept 2>/dev/null

_shellpilot_toggle() {
  if [[ $_SHELLPILOT_ENABLED -eq 1 ]]; then
    _SHELLPILOT_ENABLED=0
    _shellpilot_cancel
    _SHELLPILOT_SUGGESTION=""
  else
    _SHELLPILOT_ENABLED=1
  fi
  _shellpilot_render
  zle reset-prompt
}
zle -N _shellpilot_toggle
bindkey '^X^S' _shellpilot_toggle 2>/dev/null # Ctrl-X Ctrl-S: toggle