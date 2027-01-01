- **The chat picks its agent with Ctrl+A; Tab moves the focus (chat-v3-c5).** `Ctrl+A`, a click on
  the header's agent name (for a multiplexer that swallows `Ctrl+A`, GNU screen), or a window opened
  with no recipient opens the agent selector over the thread: the team in its order (master, then
  `roles.toml`'s roles, then the panel's other agents), each with its state and unread count, then
  `@all`. Typing filters (`@` optional), the arrows select, the wheel scrolls the list, `Enter`
  switches to that agent on its own draft (a name no row matches is taken as typed), and `Esc`
  keeps the conversation and its draft (a window opened with no agent stays open as a broadcast:
  a second `Esc` closes it). A text that is only `@prefix` becomes the filter. The `to:` field no
  longer takes the keyboard. `Tab` / `Shift+Tab` now cycle the chat's states, Compose → History
  (the newest message) → the focused pending card (a report is selected, a question's panel takes
  the keyboard) → Compose, and never switch agent; a `Tab` inside a paste is still text, and `Tab`
  outside the chat is unchanged.
