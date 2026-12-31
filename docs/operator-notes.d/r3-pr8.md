- **busmon's chat has no bars, bands or boxes, and asks you in a panel above the input** (board-plan-chat-r3
  PR 8). How a message is drawn: see
  `chat-simple-1`. A click anywhere on a long message, or Enter on it once selected, unfolds it and folds it back
  (Enter on an unfolded report opens its page); the row a click acts on lights up under the pointer. A question is a line in the thread, `◆ <question>  answered 23:03`,
  with your answer once under it. **Under 151 columns the focused item's question is
  in a panel above the input** (from 151, see `uxB3`): `↓` on an empty input, Ctrl+R or a click on it gives it the keyboard, `↑↓` choose
  (nothing is sent), Enter or a click on an option answers, Ctrl+T shows the next question. **Esc puts the
  question off first** (it stays pending and counted; Ctrl+R or Ctrl+T brings it back) **and closes the
  chat on the second press.** A drain, install, retro or promotion question still opens its own page. `chat.backgrounds` is now off by
  default; Markdown code blocks have a background and inline code its own colour, everywhere busmon
  draws Markdown.
