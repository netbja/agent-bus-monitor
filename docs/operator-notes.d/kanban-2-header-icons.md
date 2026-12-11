- **busmon's header services carry icons and hover labels; the Agents footer line is gone**
  (busmon-kanban step 2): with `display.icons = "nerd"` bus, health, dispatch and missions show a
  Nerd Font icon coloured by state, then one word (`agent-font` uses ⇄ ♥ ➤ ⚑; `off` keeps the dot and
  the name). A running change reads `missions running · tests 12/40` in the header (`running` alone
  when the project name would not fit) instead of under the Agents table. Resting the pointer on a
  service, or clicking it, shows a one-line label of fixed words and the state word (gone on a key, a
  move off, or after 4 s); clicking health still opens F5. busmon now asks the terminal for every
  pointer motion; outside the idle view a motion is not input, so a resting pointer no longer holds
  off the idle view or Activity's follow resume. F1 lists the icons.
