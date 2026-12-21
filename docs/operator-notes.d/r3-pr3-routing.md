- **busmon's Board has a For you column again, and groups key on the cause word** (board-plan-chat-r3 PR 3,
  §1.1, §3 C1 and C7, §6 Q1 A): the columns are In progress, Review, For you, Blocked (`d` adds Done).
  A card whose next action is the person's (an ask, a merge ready for `m`, an agent waiting on the
  person on the task it holds, a `--needs` report, a gate on the person) is in For you and in no other
  column, whatever its stage; an item with no task is a For you card of its own. Review no longer
  puts merge-ready cards first. Three or more cards of one column with the same cause word
  (`blocked`, `failed`, `unclosed`, `stale`, `body lost`, `conflict`) fold into one line
  `▸ <word>  n`, whoever owns them; a click or `enter` unfolds it, and `w` on a group nudges only
  when all its cards have one owner. B3's banner is gone: the header's `◆ N for you` stays on the
  Board. A card's second line no longer repeats its title (`merge · <title>: ready…`).
