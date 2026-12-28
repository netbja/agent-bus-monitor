- **A paste's line breaks are made one kind by the functions that take it** (ui-paste-cr; `pasteBreaks`, in
  `pasteCompose` and `notifyPaste`). LF, CRLF and a lone CR (what `tmux paste-buffer -p` sends) all give
  the `[Pasted …]` block in the chat, from the terminal or from Ctrl+V; the agent selector's filter and a
  notification field take the first line. A new function that takes a paste calls `pasteBreaks` too.
