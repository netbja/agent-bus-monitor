- **busmon goes back to auto-scroll by itself (follow-resume).** The setting `display.follow_resume_after` (Display,
  "Back to auto-scroll after"; 0, the default, is off) returns Activity, once scrolled away from its newest lines,
  to auto-scroll after that long without input (a key, a click, the wheel), as G would; an expanded line closes
  with it. Nothing moves while auto-scroll itself is off (`display.follow`), or while a dialog waits for you.
  It applies at the next poll.
