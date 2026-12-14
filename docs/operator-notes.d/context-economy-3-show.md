- **`agentbus show <id>` prints one bus entry whole (context-economy §8.3).** It reads what `history` reads,
  the archive on this host and then the live streams, through the same function. It prints the entry's
  stream, kind and time, who sent it and to whom, its ref, task, subject, head and decision when it has
  them, then its full text: a report's or a verdict's `full`, a cmd's command. Unlike `history --thread`,
  an entry whose ref is the id is not printed. A body's control and bidi characters print as visible
  escapes (`\x1b`, `‮`); newlines and tabs stay. A missing id exits 1, and anything but a full
  `<ms>-<seq>` id is a usage error. Observers may run it.
