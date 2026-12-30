- **busmon's chat has no bars, bands or boxes, and asks you in a panel above the input** (board-plan-chat-r3
  PR 8). An agent's message is `● <agent>` with its text under it, yours starts `› `, the time at the right;
  a report is one line, `▸ REPORT · <headline>`. A message over 8 lines shows its first 5 and `▸ n more
  lines`: a click anywhere on it, or Enter on it in History, unfolds it and folds it back; the row a click
  acts on lights up under the pointer. A question is a line in the thread, `◆ <question>  answered 23:03`,
  with your answer once under it, `↳ you 23:03: <words>`. **Under 151 columns the focused item's question is
  in a panel above the input** (from 151, see `uxB3`): `↓` on an empty input, Ctrl+R or a click on it gives it the keyboard, `↑↓` choose
  (nothing is sent), Enter or a click on an option answers, Ctrl+T shows the next question. **Esc puts the
  question off first** (it stays pending and counted; Ctrl+R or Ctrl+T brings it back) **and closes the
  chat on the second press.** A drain, install, retro or promotion question still opens its own page. The
  agent's status is under the input, its three LEDs a space apart. `chat.backgrounds` is now off by
  default; Markdown code blocks have a background and inline code its own colour, everywhere busmon
  draws Markdown.
