- **busmon's chat: thin bars and the Neural Wave** (chat-v21-visuals, chat v2.1 §1, §2): every message
  bar, the answers' block and the composer's left accent are a thin `│` (U+2502), in the colour they
  had; the composer's focus shows by its colour, mint while the text has it. While the agent works, the
  status line shows a five-cell wave, `▁▂▄▂▁  master · working · 12s`, eight frames at 140 ms, in place
  of the Braille spinner. Same tick chain as before: it moves only while the chat is open on a working
  agent, stops when the chat closes, the agent changes or stops working; `*` where the blocks cannot be
  drawn (ASCII), a static `●` with `display.animations` off.
