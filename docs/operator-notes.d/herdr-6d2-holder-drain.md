- **How `agentbus holder drain` moves one agent (herdr exit step 6d2, dev-review D2, `holderdrain/`).**
  It finishes an older holder build's drain on the person's word, never automatically. Nothing is done
  while any holder socket of the project does not answer (its terminals would be unseen). Each agent
  whose live terminal is on an old build, in name order, one at a time, is moved by the reload
  protocol (`agentbus reload`'s, on the holder):
  1. the reload intent, so the dispatcher neither wakes nor clears it, and a wake being typed is
     waited out (10 s). It is the drain's own by its nonce: renewed right before the close, right
     before each start and every minute of the proof wait, and ended by the drain only while it is
     still its own; lost to another operation, it stops the drain at that step;
  2. the new holder's check that it can start this very launch (10 s), then the same idle process
     re-checked, and its terminal the role's only live one on every holder of the project: a holder
     that gives no answer stops the drain, another live terminal under the agent's name skips it
     (close that one by hand first);
  3. the old terminal closed and its program gone, so two clients never run one session;
  4. the new terminal started on the current build with its `{p}:resume` session and profile, once
     more when that start is known to run nothing (refused, or its program ended before its proof);
  5. its proof within 3 min: its client's own word, the session its SessionStart hook names on the
     very process in the new terminal. A client with no such hook is taken for moved once its program
     has run 10 s, and its line says so;
  6. the swap ledger's `reloaded` entry and a `relaunch` event.
  A second failed start or a missing proof stops the drain (exit 1); the ledger records it, and the
  drain prints the way back: `agentbus --project <p> pop <role> …` when no holder has the role live,
  else `agentbus --project <p> attach <role>`. An unproved new terminal is left running. An agent that
  declares or shows `working`, is `blocked`, has a person active, a typed unsent line, a swap in
  progress or background work running (spec 4.3b, judged over a 10 s CPU window after a first look)
  is waited for, or skipped with `--once`. Codex, Grok, Kimi and agy have no
  authoritative background source, so they always read unknown, and only the person's yes
  moves them. Only when every holder still answers and
  nothing is left on an old build does it run `service gc` and write `holder-drained`.
  `termhost.Term` now carries the terminal's client profile (`Profile`), which the look judges with.
