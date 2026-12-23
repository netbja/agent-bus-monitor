- **A request body past the stream's day is archived, not lost** (body-lost-fix). `{p}:cmd`
  keeps about 1000 entries (about a day here), but the history archive keeps every body. busmon,
  `agentbus board`, `board drift` and `request` now ask this host's archive for a body the stream
  trimmed: it reads `archived` ("body archived" in busmon, with no alert, and no `body-lost`
  drift). `missing` ("body lost") now means neither holds it, and a failed archive read leaves
  the availability unknown. `agentbus thread <id>` adds the archived entries when the stream
  lost the thread's root, each marked `(archived)`. A busmon on another host, with no archive,
  still says "body lost" for a trimmed body. What acts on a body reads the archive too
  (body-lost-accept): `request accept`, `request reopen` and `request next` take an archived request,
  and `subscribe` (drain included) and the local peer deliver a pending entry the stream trimmed from the archive. The
  accept, done and reopen scripts refuse ("request replaced") when the task was sent again while the archive was read. The local peer accepts and
  completes the entry it was given, not the task: a request dropped and sent again under the same task gets its own
  answer, and the older entry none. A body the archive
  redacted counts as missing. An ordinary message trimmed before the agent ever read it is still not
  redelivered (it is in no pending list; `✂?` marks the gap).
