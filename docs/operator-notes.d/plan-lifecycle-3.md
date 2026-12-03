- **Every plan is adopted through a draft and the person's typed yes (plan-lifecycle step 3, spec §A4, Q2).**
  - **`plan load` takes no path:** `plan load`, or `plan load <qid>`, loads only the recorded draft the
    person approved. The old `plan load <path>@<commit>` is refused, approved draft or not, with "plans are
    adopted through a draft and the person's yes: agentbus plan draft <path>@<commit>, then plan load".
    There is no bypass flag. To recover a file written by hand, draft it.
  - **`plan draft --from <file>`** is `plan draft <file>@HEAD`. It is refused while the file has
    uncommitted changes (modified, staged or untracked), naming it. Any branch works, unpushed included.
  - **The draft records the file's blob** (`git rev-parse <commit>:<path>`). `plan load` re-reads it at that
    commit and refuses when it differs, or when the record has none (a draft made before this change):
    draft it again.
  - **At a minor release, docs publishes the release recap** as a report to the architect, which wakes it.
    The architect drafts the next plan (`agent-bus-onboard` §7), and docs never edits the plan.
