- **The person merges from busmon with a typed yes that master checks once (merge-ready step 3).**
  - **`m`** on a merge row (the popup, or the merge page): on a row that is not mergeable the footer
    says `m: not ready — <first reason>` and nothing opens. On a mergeable row a confirm asks
    `Merge PR <n> (<head12>)? Type yes`; an amber row on `CI not read` alone states that reason
    first. `yes` writes one typed reply to master, ref `merge:<n>:<16 hex nonce>`, qid the full head
    (`bus.TypedMergeApproval`). busmon refuses `m` in an agent's environment (`AGENT_BUS_AGENT`, a
    registered agent among its ancestors, an ancestry it cannot read) when it opens and again
    before it writes. `TestOnlyBusmonWritesMergeApprovals` holds the writer to `cmd/busmon/`.
  - **`agentbus merge approved <pr> <head> <ref>`** is master's check before a merge, refused to
    any other caller. It passes once: the typed yes at that ref and head, at most
    `merge.approval_max` old (30m, the person's, at most 24h), the merge queue current (its last
    pass succeeded and is at most 10 minutes old) and listing the PR mergeable at that head. The
    yes is then consumed in `{p}:merge:used` (a record, master's alone under the ACL). Exit 1 says
    why; nothing is consumed then, except an expired yes. The write, the use and the expiry are
    audit lines (`merge-approval`).
  - **`p`** picks `conflict`, `CI red`, `request changes` or `other`, then opens the compose window
    prefilled `[problem: <kind>] PR <n> (<head>): `. `request changes` and `CI red` go to the PR's
    author (its branch's request owner), with master's copy as a note that wakes nobody; the others
    go to master. During a triage walk `p` stays the previous item. On a merge page the footer
    shows `m merge` and `p problem` in place of the `Y copy checks` and `n p` hints; both keys still
    work.
