- **busmon's Plan unfolds, several groups open** (`uxP2`, redesign build plan §5.2). The tab opens with the first
  group that has a task to do. `enter` or a click on a group's row opens or folds it, the row held on its screen
  line; the others stay. **`F`** opens every group shown when one at least is folded, else folds them all. `j`/`k`
  stop only on the rows drawn. The groups open are in busmon's memory only and start again with another plan.
  - **A task's line:** its number (the order in the group), title, owner, state in words, priority mark, age. The
    state: `waits for you: question` (or `merge`, `prompt`, `answer`, `your task`), `in review · foureyes`,
    `blocked · <reason>`, `in progress`, `can start`, `after <title of the task it waits on>`, `merge queue` (a merge
    you cannot do yet), `? state unknown` after a failed read; `+1` counts the ones left out. The age is since the
    request's last change of state, the oldest open review or the oldest question. The tree's `├─`, the columns'
    names and the Impact column are gone: Impact is in the inspector.
  - **`W`** lists the same tasks under what each waits for, each heading with its count: Waits for you, Blocked, In
    progress, In review (the merge queue too), Can start now, Waits for another task; `State unknown` when a read
    failed, `Merged` after `d`. A heading with no task is not drawn. `W` again gives the groups back, the selected
    task's one open.
  - `F`, `W` and `d` keep the selected task selected and on its screen line while the list can scroll. A task that
    leaves the list hands the selection to its neighbour. A filter whose matches are all in folded groups opens
    the first of them.
