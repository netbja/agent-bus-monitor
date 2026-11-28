- **A delegated holder keeps its own cgroup tree (resource-limits step 4d-1), dormant until 4d-2.** In a holder
  unit marked delegated (`AGENTBUS_HOLDER_DELEGATED=1`, which 4d-2's unit text writes with `Delegate=yes`), the
  holder moves itself into `holder/self` with its own cap, the new `limits.holder_self_max` (2G, the person's, per
  host), and starts each pane in its own `holder/agents/<project>.<role>.<term>/client` with cap B
  (`limits.agent_memory_max`, `limits.agent_swap_max`, a percentage worked out from RAM), by `CLONE_INTO_CGROUP`;
  no `systemd-run`. A cgroup it cannot make refuses that start (never a pane in `holder/self`); a cap it cannot
  write starts the pane uncapped in its own leaf and the holder's log says `no cap B: <reason>`. At a terminal's
  end what is left in its cgroup is killed and the cgroups removed. Without the marker nothing changes: scopes as
  in 4b. A nested cgroup that vanishes mid-kill no longer fails the wait.
