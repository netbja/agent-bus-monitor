- **busmon captures the attach prefix (settings-key-capture (2)).** In Settings, Enter on "Attach prefix key" arms
  a capture, "press a key…": the next key press is the value, read by its own name in lowercase (`f12`,
  `ctrl+x`), judged at once by the setting's rule (f1-f12 or ctrl+<letter>, not a reserved one) and the
  per-client free-key check, and written only when both pass. A refused key keeps the old value, says why and
  stays armed. Esc cancels; ctrl+c (quits busmon), ctrl+z (suspends), ctrl+s and ctrl+q (flow control) are never
  captured. `e` switches to the text entry, for a key an SSH session or tmux does not pass through.
