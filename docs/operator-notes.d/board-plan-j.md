- **A Board card that changes column flies there (board-plan-refinements §8, PR J: the shuttle).** Over 1.15 s
  the card folds to one line where it stood, rides the headers' rule as `▐ title ▌` (accent) with a fading
  `━` wake, then unfolds line by line in its new column while the cards around it close up; ASCII drawing
  shows `[ title ]` and `=`. The move itself applies at once: the column counts follow what is drawn (the
  card counts in its old column while it folds, in neither on the rail), the frame's card total counts the
  card in flight once, and the list's selection never moves. One shuttle at a time: another move meanwhile
  is drawn at its end state. A resize, a tab change, `display.animations = off` or `NO_COLOR` ends the
  flight at once. The timing comparison (1200/2600/1150 against 800/1600/850 ms, strip/ink/shuttle, on 5.4 h
  of this project's captured events) is `go test ./cmd/busmon -run TestMotionTimingComparison -v`.
