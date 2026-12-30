- **busmon's Plan sets its groups against the states** (`uxP1`, redesign build plan §5.1). The first line is
  the plan's name, `21 of 34 merged` and a 68-cell bar. The word is `merged` only when every done task names a
  merge (a pull request, a delivered ref, or a request the merge closed), else `done`; `K done on the Board, not
  in the plan` stays. Then the Board's own diagnosis; a stall of the plan that it does not say keeps its amber `⚠`
  line. Then `You: one merge, two answers and one task of yours`, not drawn when there is nothing; `? merges`
  after it names a source not read.
  - **Eight columns, each with its total:** merged, merge, review, working, for you, blocked, ready, waits. Each task
    is in one: a merged task stays under merged whatever is asked on it, a merge you can do is under merge in amber,
    any other task that waits for you is under for you, else its stage's column. A group's row has `8/12`, then its
    tasks' numbers, `+3` for those with no room (amber when one of them waits for you). A click on a number opens the
    group and selects the task; one the filter hides is a click on the row. The groups' bars are gone.
  - **By width:** numbers from 120 columns; a count per cell from 100 to 119, or where the chat leaves the page under
    110 cells; under 100 the groups keep their bar and counts in words, and the first line its counts.
  - **The inspector is at the right from 149 columns** (was 120), where the columns keep 110 cells beside it; else
    the strip is under the list.
