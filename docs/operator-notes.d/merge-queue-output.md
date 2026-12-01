- **`agentbus merge-queue` prints sections with aligned columns (the person's idea i30).**
  - **The sections:**
    - Ready to push: each PR's `#<n>`, subject, head, approvers, CI, and its one conflict state
      (`clean`, `conflict: <files>`, `unknown: <why>`), checked against the base the footer names;
    - Approved not pushed;
    - Superseded, awaiting a new head: open PRs approved only at an older head (merge-ready 1b's
      rows, `stale`, `rewritten` or `older: … (<why>)`, with the head approved and its
      approvers), then heads dropped as superseded in the last 24 h. Such a PR is never under
      Ready to push.
  - **The dropped heads** are one line, `dropped: N (X merged, Y superseded)`.
    `--dropped [--since 24h]` lists them.
  - **URLs** only with `--urls`; `--json` always has them.
  - **An unknown queue** (an unreadable record, a failed pass, not computed yet) is a `warning:`
    line, exit 0. `--strict` makes it exit 2, as every unknown did before. It exits 64 only when
    no section lists a row (ready, blocked, approved not pushed, an older approval, a recent
    superseded head); the dropped line alone does not count. `--dropped` exits 64
    when it lists none, and an unreadable list is a warning, never "none".
  - **`--json`** is the record as before, plus `warning`, `dropped_summary`, `superseded` and,
    with `--dropped`, `dropped_list`.
  - **Gone from the text:** the `conflict check:` line (each row says its own why) and the
    `approved but conflicting` line (those PRs are rows, `conflict: <files>`).
