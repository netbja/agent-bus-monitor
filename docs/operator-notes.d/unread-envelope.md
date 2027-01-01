- **busmon's unread mark is an envelope (✉), and the badge opens the chat at the oldest unread entry.** The unread
  dot used to be the same glyph as an agent's working LED; it is now U+2709, in Activity's mark column,
  the header badge (`✉ 2 unread`, `✉ 2` below the wide tier), For you and master's last-message line.
  It counts only what is addressed to you by its own fields: an agent that waits for you shows in For
  you, its report to another agent is no longer counted. A click on it, or `u`, opens the chat on the
  sender of the oldest unread entry, scrolled to it; again, the next one, and the oldest after the
  last; with none, a flash says `nothing unread`. An entry no chat shows (a dispatcher's notice, an
  agent with no status, one older than the thread) opens its page. A plain message is read when the
  open chat on master shows it, or when the envelope goes to it in any agent's chat; a report once you
  act in the chat after its end was shown there (`chat-simple-2`), it is unfolded or its page opened; `c` and `master N new` leave a report unread. The envelope never
  sets Activity's filter: while one is on, Activity's title shows `filter: <text>  ×` and a click
  on it clears it, as Esc does. `is:unread` typed after `f` still lists the unread lines.
