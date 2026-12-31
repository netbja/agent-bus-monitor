- **Capped runs share the machine: a limit of runs at once, and automatic sizes** (remote-nodes §3, §3.1).
  `agentbus run --cap`, `agentbus check` and a gated role's Stop take one of `limits.command_slots` slots,
  for all projects of the account; one more waits `limits.command_wait` (10m; a Stop 30 s). With none free
  by then, `run --cap` exits 75 with `not run`; `agentbus check` exits 1 with `no check run`; a Stop goes
  through, its check recorded `unverified` and no try counted, so `request done` refuses. `auto`, the default, gives one slot for each 4 cores and 4 GiB, at least 1, with no
  ceiling, and `limits.command_memory` is now `auto` too instead of 8G: 3/4 of the holder's memory limit
  shared by the slots (the number you set, if you set one), at most `limits.agent_memory_max`. 4 cores and 8 GB give 1 run of 2.4G, 12 cores
  and 62 GB 3 of 9.3G, 128 cores and 1 TB 32 of 14.4G. The cgroup limits above agentbus (a container's, a user
  slice's) count, and a CPU quota found there is set on the run's own cgroup, where Go reads it. A value
  already in `config.toml` stays; `"off"` for the slots removes the limit. Where `RLIMIT_AS` is the only
  memory cap, `auto` never goes under 8G: it counts address space, and no Go build starts at 1.2G. The slots are `flock`ed
  files in `~/.local/state/agentbus/slots`, inherited by the command, so a killed `agentbus run` does not
  free the slot of a command still going. Where that folder cannot be written (a client's sandbox), the
  run goes on without the limit and says so. A Go build cache on a tmpfs counts in the run's memory: keep
  it on disk on a small machine.
