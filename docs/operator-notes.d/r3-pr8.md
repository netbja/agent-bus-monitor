- **busmon's chat has no bars, bands or boxes in its messages** (board-plan-chat-r3
  PR 8). How a message is drawn: see
  `chat-simple-1`. A click anywhere on a long message, or Enter on it once selected, unfolds it and folds it back
  (Enter on an unfolded report opens its page); the row a click acts on lights up under the pointer. A question you answered is a line in the thread, `◆ <question>  answered 23:03`,
  with your answer once under it; one still open is on the card (`chat-simple-3`). `chat.backgrounds` is now off by
  default; Markdown code blocks have a background and inline code its own colour, everywhere busmon
  draws Markdown.
