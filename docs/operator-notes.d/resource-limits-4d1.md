- **A delegated holder keeps its own cgroup tree (resource-limits step 4d-1), dormant until 4d-2.** In a holder
  unit marked delegated (`AGENTBUS_HOLDER_DELEGATED=1`, which 4d-2's unit text writes with `Delegate=yes`), the
  holder moves itself into `holder/self` with its own cap, the new `limits.holder_self_max` (2G, the person's, per
  host), and starts each pane in its own `holder/agents/<project>.<role>.<term>/client` with cap B
  (`limits.agent_memory_max`, `limits.agent_swap_max`, a percentage worked out from RAM), by `CLONE_INTO_CGROUP`;
  no `systemd-run`. A cap it cannot write sets none (both limits back to `max`) and the log says
  `no cap B: <reason>`; a terminal's cgroup it cannot make with cap B is made again uncapped, still the
  terminal's own, said the same way; one it cannot make at all refuses that start: a pane is never born in
  `holder/self`. A setup that fails
  partway is undone, and the holder runs as before. At a terminal's
  end what is left in its cgroup is killed and the cgroups removed. Without the marker nothing changes: scopes as
  in 4b. A nested cgroup that vanishes mid-kill no longer fails the wait.
