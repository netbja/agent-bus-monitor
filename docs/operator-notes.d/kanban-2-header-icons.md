- **busmon's header services carry icons and hover labels; the Agents footer line is gone**
  (busmon-kanban step 2; ui-state-line): with `display.icons = "nerd"` bus, health, dispatch and missions show
  a Nerd Font icon beside their name (`agent-font` uses ⇄ ♥ ⇉ ⚑; `off` none), the first thing to go for room. A
  running change reads `Missions tests 12/40` in the header instead of under the Agents table. Resting the pointer on a
  service, or clicking it, shows a one-line label of fixed words and the state word (gone on a key, a
  move off, or after 4 s); clicking health still opens F5. busmon now asks the terminal for every
  pointer motion; outside the idle view a motion is not input, so a resting pointer no longer holds
  off the idle view or Activity's follow resume. F1 lists the icons.
