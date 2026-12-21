# Screen fixtures

Captured 2026-10-10 with `herdr pane read <pane> --source recent --lines 40`
(herdr 0.9.3, session `busmon`). Files for clients whose signature has `ANSI`
set (claude, codex) were read with `--ansi` and keep their escapes and `\r`.
Spec §10 records what each state means.

| File | Source |
|---|---|
| `claude-empty.txt` | REAL — fresh Claude Code 2.1.296 in a dedicated probe pane, dim `Try "…"` placeholder |
| `claude-idle.txt` | REAL — same pane after a turn, empty `❯` |
| `claude-typed.txt` | REAL — `zz-probe` typed (send-text, no Enter), then cleared with `ctrl+u` |
| `claude-busy.txt` | REAL — turn running (`✶ Kneading… (4s · ↓ 94 tokens)`), herdr `working` |
| `claude-modal.txt` | REAL — `AskUserQuestion` menu (`❯ 1. Red`), herdr `blocked`; dismissed with Escape |
| `codex-empty.txt` | REAL — w2:p1, idle, unfocused |
| `codex-typed.txt` | REAL — w2:p1 with `zz-probe` typed, then cleared with `ctrl+u` |
| `codex-scroll.txt` | SYNTHETIC — `codex-empty.txt` with its last footer line replaced by a transcript-scroll footer carrying `enter/esc latest` (spec §10 "Modal hazard"); not reproduced because it needs keystrokes in a peer's live session |
| `kimi-empty.txt` | REAL — w4:p1, idle, unfocused |
| `kimi-typed.txt` | REAL — w4:p1 with `zz-probe` typed, then cleared |
| `kimi-spinner.txt` | SYNTHETIC — `kimi-empty.txt` plus a `🌒 · Tip: …` line above the input box (Kimi 2.1 spinner form, spec §10 findings); reproducing it needs a prompt to the peer |
| `grok-empty.txt` | REAL — w3:p1, idle, unfocused |
| `grok-typed.txt` | REAL — w3:p1 with `zz-probe` typed, then cleared |
| `agy-empty.txt` | REAL — w5:p1, idle, unfocused |
| `agy-typed.txt` | REAL — w5:p1 with `zz-probe` typed, then cleared |
| `agy-approval.txt` | SYNTHETIC — top of `agy-empty.txt`, input box replaced by an approval menu with a `> 1. Yes` line and an `esc to dismiss` banner (spec §10 "Modal hazard"); reproducing it needs a prompt to the peer |
| `agy153-empty.txt` | REAL — agy 1.5.3, 2026-11-07 live probe (agy-client spec §3.3): `-i` with a 10.9 KB prompt answered, idle input box, throwaway pane, plain `herdr pane read --source visible`. The current signature reads it ready (checked; the case is the implementation's) |
| `agy153-typed.txt` | REAL — the same pane with `zz-probe` typed, then cleared with `ctrl+u`; reads not ready |
| `agy153-approval.txt` | REAL — the same pane on a `request-review` approval menu (`> 1. Yes, run command` … `4. No, cancel`, `esc to cancel`); reads not ready. Replaces the need for the SYNTHETIC `agy-approval.txt` |
| `<client>-old-empty-typed.txt` (claude, codex, kimi, grok, agy) | DERIVED — last 12 lines of `<client>-empty.txt` (an OLD empty input box in scrollback) above the last 28 lines of `<client>-typed.txt` (the CURRENT box with `zz-probe` typed); must read not ready. Escapes and `\r` kept as in the sources |
| `<client>-old-typed-empty.txt` (same clients) | DERIVED — last 12 lines of `<client>-typed.txt` above the last 28 lines of `<client>-empty.txt`; must read ready (only the current box counts) |
| `claude-trust.txt` | REAL — 2026-10-27, Claude Code in a fresh untrusted folder, throwaway probe tab (herdr 0.9.5, `--ansi`); herdr reported `blocked` (`../herdr/agent-get-claude-trust.json`, the real reply) |
| `claude-trust-353.txt` | REAL — 2026-12-22, Claude Code 2.1.354 in a fresh untrusted folder, throwaway pty read through `screen`; styles stripped, the folder renamed, the rule restored (the unfixed emulator drew its REP as letters). The words date from 2.1.353 |
| `codex-hooks.txt` | REAL, plain text — the tail of reviewer-codex's pane (w2:pE) stuck on Codex's hooks review, read by master with `herdr pane read` on 2026-10-27 ~20:49; no ANSI (the Dialog match strips escapes anyway) |
| `claude-trust-then-ready.txt` | DERIVED — `claude-trust.txt` above the last 28 lines of `claude-empty.txt`: the dialog accepted (or quoted) above a ready prompt; must read ready, never blocked |
| `codex-hooks-accepted.txt` | DERIVED — `codex-hooks.txt` above the last 28 lines of `codex-empty.txt`; must read ready |
| `codex-hooks-accepted-close.txt` | DERIVED — `codex-hooks.txt` right above the last 6 lines of `codex-empty.txt` (the ready input box): the dialog words inside the bottom window, yet the pane is ready; pins the not-ready guard |
| `claude-modal-then-ready.txt` | DERIVED — `claude-modal.txt` above the last 28 lines of `claude-empty.txt`: a question menu answered, far above a ready prompt; must read ready, never blocked (step 2b) |
| `claude-modal-accepted-close.txt` | DERIVED — `claude-modal.txt` right above the last 5 lines of `claude-empty.txt` (the ready input box): the menu words inside the bottom window, yet the pane is ready; pins BlockedOn's not-ready guard |
| `agy153-approval-accepted-close.txt` | DERIVED — `agy153-approval.txt` right above the last 4 lines of `agy153-empty.txt` (the ready input box): the old menu still inside the bottom window and tripping agy's screen-wide Modal; must not read blocked (reviewer-codex) |
| `agy153-approval-then-ready.txt` | DERIVED — `agy153-approval.txt` above the last 28 lines of `agy153-empty.txt`: an answered approval scrolled up; must not read blocked |
| `old-prompt.txt` | DERIVED — `kimi-empty.txt` plus an earlier `[agentbus#abc123]` wake line in the transcript, for the nonce test |

`../herdr/*.json` are real replies (`agent get`, `pane get`, `pane process-info`,
not-found errors, `wait-output` timeout) except `prompt-ok.json` (trimmed real
shape) and `prompt-stalled.json` (SYNTHETIC: the error object shape with code
`agent_prompt_stalled`, seen in the Kimi probe but not saved then).
`agent-get-claude.json` is the real reply from the probe pane.
| `<client>-multiline-typed.txt` (claude, codex, kimi, grok, agy) | DERIVED (herdr exit 5d, the architect's EmptyInput ruling) — `<client>-empty.txt` with its prompt line empty and `second line` on a second input line inside the box; must read not ready and not empty. A real recording needs a logged-in client: a person's step-3 task |
| `<client>-returned.txt` (same clients) | DERIVED — `<client>-typed.txt` with `zz-probe` replaced by `a queued message`, as the text a client puts back into its input (Esc on a queued message); must read not ready and not empty. A real recording (the client's own return) is a person's step-3 task |
| `codex-rate-limit.txt` | REAL, styled — reviewer-codex's terminal (holder, `Screen` 60 lines, styled) stuck on Codex's rate-limit menu "Approaching rate limits / Switch to gpt-6-luna for lower credit usage? / › 1. Switch …", captured live on 2026-11-16 ~23:20 (codex-cli 0.169.0); must read blocked, naming the question, and never ready |
| `codex-multiline-blank.txt` | DERIVED (reviewer-codex on 5d) — `codex-typed.txt` with a shaded blank line and a shaded `agentbus#a1b2c3` line added inside the input block: the box ends at the first unshaded line, not at the blank one; must read holding the token |
