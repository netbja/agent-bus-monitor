- **busmon's "waits for you" count is the Board's For you column** (busmon-kanban step 3): the header
  strip (decide + merge), the idle view's count and the projects page's "for you" now count the same
  cards, placed from each task's records (For you > Blocked > Merge > Review > In progress). A merge
  counts only when your `m` may do it; an approved merge still amber (CI, state) is the Merge column's
  and no longer in the strip. The stall-guard items are the alert line's, not counted. Stale, body
  lost, a review held past 24 h and an unclosed review are marks on a card, never a column of their
  own. Tab 1 still draws Now: the Board's renderer is step 4.
