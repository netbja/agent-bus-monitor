- **An open PR approved only at an older head is now an amber row (merge-ready step 1b, the
  person's Q3).**
  - **The link:** its request on the board, by the PR's branch **and** the approval's subject
    (the task, or `pr-<task>`), never the branch alone.
  - **The row:** it goes to `{p}:mergequeue`'s `blocked` field, with these states:
    - `stale`: the approved head is an ancestor of the PR's, or master dropped it as
      superseded (`agentbus merge-queue drop <head> superseded`);
    - `rewritten`: it is not an ancestor;
    - `older`: git could not say.

    It names the approved head and its reviewers. Never mergeable: a fresh review of the
    current head is what it waits for.
  - **What the pass does:** it may fetch a PR's branch, objects only and no ref written, to
    judge it.
  - **Not shown yet:** busmon shows these rows from step 2.
