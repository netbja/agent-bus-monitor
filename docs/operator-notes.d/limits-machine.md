- **`agentbus limits machine` shows what this machine gives**: cores, quota and memory found, what `auto` is worth
  here, where each setting comes from, the capped runs going, and what used the CPU of each running agent (capped
  runs, the client's other children, the client). Read-only, no project, no broker. It says whether sending the tests to
  another machine would help. `agentbus limits` alone still prints the bus's size and retention limits.
