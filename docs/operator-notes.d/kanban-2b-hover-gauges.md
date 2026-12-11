- **busmon's hover labels reach the gauges and the Agents flags** (busmon-kanban §7.2, step 2b): a pointer
  resting on a gauge's provider icon (`display.icons` nerd or agent-font, wide header) says that provider's
  quota state (`claude — usage quota of its accounts (busiest window 62% used)`, `held until 15:44`, `not
  measured yet`); on an agent's flags cell it says what each flag drawn there means (`held: its provider's
  quota is held, no wake · code-intel ✗: its code index is not working`). Fixed words only: a fallback
  profile, a lost agent's reason or a wake state the bus holds never reach a label. A click shows the same
  label (and still selects the agent); it goes on a move off, a key, or after 4 s, and never shows under a window.
