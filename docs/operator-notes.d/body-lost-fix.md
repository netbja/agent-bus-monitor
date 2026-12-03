- **A request body past the stream's day is archived, not lost** (body-lost-fix). `{p}:cmd`
  keeps about 1000 entries (about a day here), but the history archive keeps every body. busmon,
  `agentbus board`, `board drift` and `request` now ask this host's archive for a body the stream
  trimmed: it reads `archived` ("body archived" in busmon, with no alert, and no `body-lost`
  drift). `missing` ("body lost") now means neither holds it, and a failed archive read leaves
  the availability unknown. `agentbus thread <id>` adds the archived entries when the stream
  lost the thread's root, each marked `(archived)`. A busmon on another host, with no archive,
  still says "body lost" for a trimmed body.
