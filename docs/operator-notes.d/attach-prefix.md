- **An attach names its way out on screen (attach-prefix, 2026-11-16; attach-bar, 2026-12-31).** `agentbus attach`
  (and busmon's `t`, which runs it) keeps the terminal's last row for `F12 then d  leave`; the agent is told it has
  one row less. The program's output is rewritten where it would reach that row (`cmd/agentbus/attachbar.go`): a new
  sequence that moves, erases or sets a region must be read there. A change of size attaches a second time, since only
  the holder can redraw. Keys typed before 500 ms of the agent's first screen are not sent (an Enter would answer a dialog
  unread); the prefix works. With `attach.bar = false`, `--observe`, or under 10 rows or 30 columns,
  there is no bar: a banner, `To leave: press F12 then d`, stands for 2 s or until a key, which is not sent unless it
  is the prefix. The outer terminal's title names the same way out for the whole attach. Ctrl-C goes to the
  agent; it never leaves. An agent page's Screen line reads `t attaches, then F12 d detaches` with the prefix in
  effect. F12 stays the default: on the person's machine it was the outer herdr, not the desktop, that took F12.
  `attach.prefix` is set in busmon's Settings (Display), with attach's own rule for a prefix from the setting:
  refused unless every client the project's roles run on (own and fallback profiles) records it `free`, naming
  each other client and its free keys. Today only F12 is recorded free, for Claude Code, Grok and Codex (codex-cli 0.169.0, its
  `f12-at-input` probe, 2026-11-16): with a Kimi or agy role, attach to it still needs `--prefix`.
