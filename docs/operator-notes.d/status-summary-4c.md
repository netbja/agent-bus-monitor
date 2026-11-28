- **busmon's compose window: a mode and a context chip (status-summary step 4c).** `Ctrl+N` cycles the message's mode:
  directive, question (sent as a directive with `intent=question`: an answer, no work) and note (`intent=note`,
  `wake=no`: read at the next wake). With no recipient a question or a note goes to master. The mode shows at the
  frame's top right, a question or a note in the For you colour, and resets when the window closes. `Ctrl+O`
  (`compose.context_key`: `ctrl+o`, `ctrl+g` or `ctrl+k`, applied live) attaches the row selected under the window
  as a chip in the text's first line (`[PR #841]`, `[board: task]`, `[ask <id>]`); only its id is sent, as
  `context=<kind>:<id>`. Backspace at the text's start removes it, the draft keeps it, and a broadcast with a mode
  or a chip is refused. The counter shows lines, and the runes against the limit only from 90 % of it.
