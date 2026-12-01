- **busmon's merge rows show the pass's verdict (merge-ready step 2).**
  - **The popup:** each merge row is `PR <n>  ● ready  <age>` or `PR <n>  ▲ <first reason>  <age>`,
    then its title on at most two lines, the second cut with `…`. Merge rows sort ready first, then
    oldest, in their own slots. Every popup row is now 4 lines high.
  - **The merge detail:** the first line is the verdict, `● Ready to merge` or
    `▲ Not ready: <reason>; <reason>`. The reviewers' lines wrap at the pane's width and are never
    cut.
  - **Blocked rows** (a conflicting PR, a PR approved only at an older head) are merge rows too,
    amber, with their own detail page. `agentbus summary` counts and names them among the merges.
  - The `m` and `p` keys come with step 3.
