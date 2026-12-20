- **The chat outlives what it opens, and drafts are kept per recipient (chat-v3-c1).** A card's page,
  the promotion's dialog or the ask's page opened from the chat suspends it; once they are closed the
  same chat comes back (scroll, focused card, draft, cursor). Going elsewhere (a tab, a project switch,
  another window, quit) saves its draft. Each recipient has its own draft with its cursor: `T` opens
  master's thread with master's draft, never another agent's; `I` reopens the window closed last. A
  second draft to one recipient is held and opens once the first is sent. Each agent's thread is kept
  as left while busmon runs (`T` still focuses the oldest card). The wheel over the chat scrolls its
  thread 3 lines; a click on "↓ N new" goes to the newest message.
