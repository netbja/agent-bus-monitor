- **The agents give way to your own programs when the CPU is short** (remote-nodes §3.1). `agentbus.slice` has
  `CPUWeight=30`, systemd's own value for background tasks (100 is the default), written by the next `agentbus up`
  and applied at once, without a restart. A capped run's cgroup has the same weight beside its agent's client, and
  its `systemd-run` scope beside your other programs. With no cgroup (macOS, a plain shell), the command is `nice` 10. None
  of it is a cap: on an idle machine a run uses every core. A host that does not delegate the `cpu` controller to
  the user manager ignores the weights.
