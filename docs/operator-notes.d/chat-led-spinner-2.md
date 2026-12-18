- **busmon's chat: the agents' LED while an agent works** (chat-led-spinner-2): the status line above
  the chat's input marks a working agent with the LED its row on the Agents page draws, a mint `●`
  (`● master · working · 12s`), in place of chat v2.1's five-cell wave. It fades in and out on the
  rows' own 3-second breath while the agent is pulsing (declared working and its pane seen running a
  turn), and stays still otherwise; the chat has no animation of its own. It follows the rows'
  rules, not `display.animations`: `waiting.fade` off, or a terminal of 16 colours or fewer, keeps it
  still, and while you type it steps once a second.
