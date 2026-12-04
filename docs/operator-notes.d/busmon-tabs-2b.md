- **`display.work_layout` is retired with the Work tab** (busmon-tabs-2b, busmon-three-tabs §9).
  The Board, Work and Requests views are gone, their keys and features moved to Now (the
  spec's migration table): the Board's alerts are Now's Needs attention rows and note column,
  `waits:` and `parallel:` its note, the Requests row's `own:` and progress line its drawer, `r`
  and `F2` Now with the filter `all`, `o` (show the folded threads) gone with the view. Nothing
  reads `display.work_layout` any more, and the registry no longer holds it: a `config.toml`
  that still sets it gets the loader's `unknown key` warning (`agentbus config`, busmon's
  settings page), with no other effect; delete the line. The Work tab's marquee (a cut row
  scrolling once) went with it. The tour's Welcome and Useful keys pages changed (tour version
  7): they show once more at the next start.
