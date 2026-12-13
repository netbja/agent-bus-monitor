- **A request done with a short `--commit` now gets its `merged` record** (plan-lifecycle §A2, G8): the
  merge queue's pass resolves the recorded commit (7 to 64 hex digits) in its own repository with
  `git rev-parse --verify`, judges the full sha, and writes `merged.head` as that full sha; a short
  commit that names no commit there, or more than one, is not judged and is tried again when the base
  moves. Before, only a full 40- or 64-digit commit was judged, so tasks closed with `--commit $(git
  rev-parse --short HEAD)` stayed "in review" in the plan.
