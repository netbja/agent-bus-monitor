- **`agentbus limits machine` shows what this machine gives**: cores, quota and memory found, what `auto` is worth
  here, where each setting comes from, the capped runs going, and what used the CPU of each running agent (capped
  runs, the client's other children, the client). Read-only, no project, no broker. It says whether sending the tests to
  another machine would help. On Btrfs, a snapshot of the slot folder keeps its inode numbers and `/proc/locks` names
  no subvolume, so a lock held in the snapshot can count one run too many: display only, a run never reads that
  count. `agentbus limits` alone still prints the bus's size and retention limits.
