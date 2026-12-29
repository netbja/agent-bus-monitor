- **busmon's "waits for you" count is the Board's one count** (busmon-kanban step 3; since `ux-b1.md` every entry, no longer every card): the header
  strip (decide + merge), the idle view's count and the projects page's "for you" now count the same
  thing; a card is placed from its task's records (Blocked > Merge > Review > In progress). A merge
  counts only when your `m` may do it; an approved merge still amber (CI, state) is the Merge column's
  and no longer in the strip. The stall-guard items are the alert line's, not counted. Stale, body
  lost, a review held past 24 h and an unclosed review are marks on a card, never a column of their
  own. Tab 1 still draws Now: the Board's renderer is step 4.
