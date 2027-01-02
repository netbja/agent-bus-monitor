- **An ordinary PR is merged from busmon with `m`, then Enter, `y` or a click on `[ Merge ]`** (ui-merge-y, the
  person's answer 1798374075081-0; merge-enter, their directive 1798724142551-0). The word `yes` is no longer typed. A PR that changes a guardrail path (roles,
  permissions, acceptance tests), or whose paths were not classified, still asks for the word `guardrail`.
  - **Enter presses the button selected**, Merge as the window opens (merge-box-mb2 says when it is Cancel); `←` `→`
    choose. `y`, `n`, esc and the clicks do not look at the selection. The other yes/no questions of busmon still open on their No.
  - **What never answers:** `m` (it opens the box), a paste, a held key's repeats, a click outside
    (it closes the box, as `n`, esc and `[ Cancel ]` do).
  - **A key with Alt closes the box, as esc does**, the guardrail one too: a terminal that delivers esc and the next
    key together makes them Alt and that key, so esc then a quick `y` or Enter would be read as Alt+y or Alt+Enter.
  - **Only what is on screen counts:** when the question, a warning or a button is cut off, or the terminal is too small,
    `y`, Enter and the click do nothing. `y` and Enter are judged at the press and again when they act, 50 ms later.
  - **The PR is looked up again first:** when its head moved, it left the queue or it is no longer ready, the box
    closes and says that nothing was sent. When it became a guardrail change, the box asks for the word.
  - **Keys that arrive within 50 ms of each other are read as a paste**, counted from the end of the drawing the first one caused, so a
    slow busmon does not take an Enter queued behind `m` for a press: press `y` or Enter alone. For 0.7 s after it, `y`,
    `e`, `s` and Enter are dropped, so a held key or the old `yes`, Enter does not reach the next card.
  - **The record is the same as before:** the proof, one reply to master with `typed=yes`, `said=yes`, and an audit
    line; `agentbus merge approved` checks the same things (one use, that head, its age). `typed=yes` on it now
    means that you answered this question in busmon, not that you typed the word.
