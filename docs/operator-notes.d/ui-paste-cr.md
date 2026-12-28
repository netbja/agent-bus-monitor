- **A paste's line breaks are made one kind where busmon receives it** (ui-paste-cr; `pasteBreaks`, at
  `tea.PasteMsg`). LF, CRLF and a lone CR (what `tmux paste-buffer -p` sends) all give the `[Pasted …]`
  block in the chat; the agent selector's filter and a notification field take the first line. A new
  reader of a paste goes after that point and looks for `\n` only.
