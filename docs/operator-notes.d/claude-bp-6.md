- **Periodic PR mining (claude-bp §6): every `mining.every_days` (14) or `mining.every_prs` (50)
  merged PRs, whichever first, the dispatcher sends sentinel one fixed directive: `Mine the last <n>
  merged PRs: run agentbus --project <p> mine --since <n>`.** The health loop checks once an hour:
  `{p}:mining` (runtime) holds the window's start (Redis ms); the first check only starts it. The merge
  count is the forge's (`gh pr list --state merged` since the start, GitHub with `gh` only); any other
  forge, or a failed read, is an unknown count, which never fires on PRs (the days trigger still does). One
  fenced script compares the start it was given, so one window sends once; with no sentinel registered
  nothing is sent and the window is kept. 0 turns a trigger off, both 0 no mining; both apply live;
  `mining.every_prs` takes 0 to 500, `mine --since`'s bound.
  **`{p}:cihist`** (a record, dispatcher-only): the CI loop's pass writes one entry per head whose
  checks finished, `{pr, author, result red|green, failing, at, n}` (the author is `CIOwner`'s,
  master when unknown); a head keeps its first result, so a re-run that turns green keeps the red;
  capped at 2000, the oldest tenth swept past it. Drafts and cut rollups are not recorded, and nothing
  is recorded while `ci.loop` is off. A failed write is named in the merge-queue record's CI reason.
  **`agentbus mine [--since <n>]`** (1 to 500, default `mining.every_prs`) prints, over the n newest
  merged PRs (gh asked for 2n, kept by merge time; unreadable: the last `mining.every_days` days by
  time, said in its first line), the reject verdicts' finding kinds repeated per path glob (the
  directories of the files a reject's text names) and the failing checks repeated across PRs, each
  with its verdict and PR ids. It prints no verdict text; a check name (forge text) is quoted, a kind
  outside the ledger's fixed set is `(unknown kind)`. **After the upgrade the person runs
  `agentbus acl sync --all`:** until then the dispatcher's user may not write the two new keys
  (NOPERM, named in the merge-queue record and the dispatcher's log).
