- **The person merges from busmon with a yes that master checks once (merge-ready step 3).**
  - **`m`** on a merge row (the popup, or the merge page): on a row that is not mergeable the footer
    says `m: not ready — <first reason>` and nothing opens. On a mergeable row a confirm asks
    `Merge PR <n> (<head12>)?`, answered with `y` or a click (ui-merge-y); an amber row on `CI not read` alone states that reason
    first. The answer writes the yes's proof, `{p}:mergeyes:pr<n>-<nonce>` (the head, the broker's time,
    a day's life; under the broker ACL only busmon and admin may write it), then one typed reply
    to master, ref `merge:<n>:<16 hex nonce>`, qid the full head (`bus.TypedMergeApproval`). A
    reply alone, which any agent can append to the cmd stream, approves nothing. busmon refuses `m`
    in an agent's environment (`AGENT_BUS_AGENT`, a registered agent among its ancestors, an
    ancestry it cannot read) when it opens and again before it writes.
    `TestOnlyBusmonWritesMergeApprovals` holds the writer to `cmd/busmon/`.
  - **Only with the broker ACL enforced.** With `broker.acl` off every client can write every
    key, the proof included, so both the write and the check refuse unless the broker says
    otherwise (`bus.MergeACLEnforced`): the connection is an ACL user, not `default`, and the
    `default` user cannot log in with no password nor with any password the host knows
    (the connection's own and its broker URL's, `REDIS_URL`'s whatever user it names,
    `REDIS_PASSWORD`, `redis.env`, each ACL user's file).
    A probe that cannot tell refuses. On this default-off setup busmon's `m` says so and writes
    nothing; the person merges in their own shell, or turns the ACL on (`./setup.sh acl on`).
  - **`agentbus merge approved <pr> <head> <ref>`** is master's check before a merge, refused to
    any other caller. It passes once: busmon's proof and the typed reply at that ref and head,
    at most `merge.approval_max` old (30m, the person's, at most 24h), the merge queue current (its
    last pass succeeded and is at most 10 minutes old) and listing the PR mergeable at that head.
    The yes is then consumed in `{p}:merge:used` (a record, master's alone under the ACL). Exit 1 says
    why; nothing is consumed then, except an expired yes. The write, the use and the expiry are
    audit lines (`merge-approval`).
  - **`p`** picks `conflict`, `CI red`, `request changes` or `other`, then opens the compose window
    prefilled `[problem: <kind>] PR <n> (<head>): `. `request changes` and `CI red` go to the PR's
    author (its branch's request owner), with master's copy as a note that wakes nobody; the others
    go to master. During a triage walk `p` stays the previous item. On a merge page the footer
    shows `m merge` and `p problem` in place of the `Y copy checks` and `n p` hints; both keys still
    work.
