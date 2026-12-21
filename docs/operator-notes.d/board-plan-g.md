- **A Board card that changes column fades there (board-plan-chat-r3 §1.3, amending board-plan-refinements §8).**
  Its rows show a background tinted Accent that fades out over 2 s; the move itself applies at once. A 50 ms
  frame is armed only while a fade runs, none at rest. A card outside its column's scroll window, a card new
  on the board and the first refresh after startup do not fade; a resize or a tab, filter or column-window
  change settles every fade. `display.animations` (on by default, under Display on the C page) turns it off;
  so do NO_COLOR and 256 or 16 colours (true colour only). The strip of last events, the fresh ink and the
  column flight built for §8 are removed.
