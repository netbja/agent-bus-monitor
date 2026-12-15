- **Typing in the compose window no longer rebuilds the dashboard.** A key that only edits the window's
  field skips `refresh`. Those keys are: a rune but `@`, Enter in the text, Backspace, Del, the
  arrows, Home, End, PgUp, PgDn (Shift or not), Ctrl+Z and Ctrl+Y. The frame draws the window, the
  dialogs and the footer over the base kept from the last full frame (compose-input-latency step 1).
  Any other key, and any poll, tail event or resize, takes the full path and redraws the base. One
  function, `fieldEdit`, decides: the coming chat's input uses it. `BenchmarkComposeKeyLive` gives
  the figure at the live sizes (on this host, 17 ms → 3 ms a key, 14.9 MB → 1.4 MB).
