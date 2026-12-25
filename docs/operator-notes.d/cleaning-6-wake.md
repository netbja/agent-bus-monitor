- **A parked agent comes back by itself when work waits for it (cleaning-up-agents step 6, §5).** The
  dispatcher relaunches it on its saved session, on the profile its resume record names and the
  manifest allows, in a new terminal, then types the wake line there. A parked pop too: auto-pop leaves
  it to this rule, so `dispatch.auto_pop_live_max` does not count it. Nothing starts while the project
  is paused or suspended, its provider or login is held, a terminal of the role runs or a holder gives
  no answer: the work waits, and the dispatcher's log says why (`park-wake-wait`). The proof is a new
  process on the parked session within 60 reads; the park record is then dropped (`park-woken`). With no
  proof the agent stays parked, master is told once per park (mark `park-wake:<role>`) with the `pop
  <role> --resume <session>` line (no session when the park and resume records disagree), and the failure counts in self-repair's budget
  (`dispatch.self_repair_every`, `self_repair_per_day`; `agentbus self-repair reset <role>` clears it); a
  wake that works counts nothing. Master is also told, once per park, when nothing can start for another
  reason than a hold: at once for a budget or a crash loop from before the park, at the second try (a
  minute) for a holder that gives no answer or a manifest that cannot be read. A process that registered without the proof is never typed to, and
  keeps the park: close it with `agentbus retire <role>`, then `pop --resume`; if it names the parked
  session later, the next try takes it as proved. It works with `dispatch.self_repair` off. A parked agent brought back
  by hand loses its record at the next pass (`park-ended`). Self-repair no longer relaunches a parked boot
  role (since step 5 it did, once the grace was over), and a parked required role no longer keeps a
  reboot's record.
