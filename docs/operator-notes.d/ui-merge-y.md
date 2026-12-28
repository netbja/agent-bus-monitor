- **An ordinary PR is merged from busmon with `m`, then `y` or a click on `[ Merge ]`** (ui-merge-y, the person's
  answer 1798374075081-0). The word `yes` is no longer typed. A PR that changes a guardrail path (roles,
  permissions, acceptance tests), or whose paths were not classified, still asks for the word `guardrail`.
  - **What never answers:** Enter, `m` (it opens the box), a paste, a held key's repeats, a click outside
    (it closes the box, as `n`, esc and `[ Cancel ]` do).
  - **A key with Alt closes the box, as esc does**, the guardrail one too: a terminal that delivers esc and the next
    key together makes them Alt and that key, so esc then a quick `y` would be read as Alt+y.
  - **Only what is on screen counts:** when the question or a button is cut off, or the terminal is too small,
    `y` and the click do nothing. `y` is judged at the press and again when it acts, 50 ms later.
  - **The PR is looked up again first:** when its head moved, it left the queue or it is no longer ready, the box
    closes and says that nothing was sent. When it became a guardrail change, the box asks for the word.
  - **Keys that arrive within 50 ms of each other are read as a paste**: press `y` alone. For 0.7 s after it, `y`,
    `e`, `s` and Enter are dropped, so a held key or the old `yes`, Enter does not reach the next card.
  - **The record is the same as before:** the proof, one reply to master with `typed=yes`, `said=yes`, and an audit
    line; `agentbus merge approved` checks the same things (one use, that head, its age). `typed=yes` on it now
    means that you answered this question in busmon, not that you typed the word.
