- **`/cleanup` in busmon settles the work that stands still** (board-plan-chat-r3 PR 9). busmon counts
  the tasks blocked over 48 h, the reviews with no gate open, the plan tasks still in review whose
  request is done and recorded merged, and the plan items with no movement for 7 days (one with no dated
  event is not counted). Past 10, a "Cleanup proposed" item is in For you, the chat and the count;
  opening it, or `/cleanup` at any time, shows what qualifies and sends nothing. **Enter there asks
  master** (recorded as yours, not as words you typed; the chat and your drafts stay as they are),
  which answers with an ask of at most 6 rows, each with its proposed verdict; busmon draws it
  as a table: `y` applies the row's, `n` keeps it as it is, `e` answers in your words, `A` applies every
  row you have seen after a question that names them. Master acts on answered rows only. The table is an
  ask from master whose question ids all start with `cleanup-`; while it is open it replaces the item. A
  row that does not fit the screen takes no `y` or `n`; one that has just come, or that an answer has
  just selected, takes none for half a second, so a held key answers one row.
