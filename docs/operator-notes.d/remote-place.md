- **`run.place` chooses where a capped command runs; `agentbus node add` declares the machines** (remote-nodes R2;
  `place` in `cmd/agentbus/noderun.go`, `noderun.Pick`). `local` by default; `auto` is here when a slot is free, else
  the node with the most free slots, else a wait here; `node` is a node first. What bites:
  - a command runs here after a try on a node **only when it surely did not run there**: the node says `ready` once it
    holds the whole pack, and the run is sent after that word. A link lost later is exit 75, never a second run;
  - a run that `run.place` had a say in always ends with a line that says where it ran; `--on local` forces this
    machine, for a test that reads the git history;
  - a run inside a run stays where it is. A test that calls `runCap` in its own process must clear
    `runslot.Env`, which the suite's own capped run sets and a local run leaves set;
  - a node that gave no answer in 5 s is left out for a minute (`<state>/nodes/<name>.down`, which `node list`
    shows); one that said no (no slot, another system, an older agentbus) is asked again at the next run;
  - `slots` of `[nodes.<name>]` replaces the number that the node computes, and only lowers one set there;
  - `node add`, `node remove` and `check --update` refuse an agent. `add` and `--update` need a key that may run any
    command; the forced command shown at the end is for the key of the runs.
