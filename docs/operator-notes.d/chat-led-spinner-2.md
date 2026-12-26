- **busmon's chat: three pulsing LEDs while an agent works** (chat-led-spinner-2, chat-pulse-leds): the
  status line under the chat's input marks a working agent with three mint `●` (`● ● ● master · working ·
  12s`), always 5 cells wide. While the agent is pulsing (declared working and its pane seen running a
  turn) a glow runs across them, eight frames of 160 ms; otherwise they stay still at full. The Agents
  page keeps its single LED. `waiting.fade` off keeps them still; 16 colours draw the levels in lime,
  green and gray, `NO_COLOR` as `●` and `◦`. While you type they step once a second, and run at full
  speed again a second after your last key.
