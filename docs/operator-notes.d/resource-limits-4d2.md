- **Cap A moves to `agentbus.slice`, and the holder unit is delegated (resource-limits step 4d-2).** `agentbus up`
  writes `~/.config/systemd/user/agentbus.slice` with `limits.holder_memory_high`, `limits.holder_memory_max` and
  `limits.holder_swap_max`, one slice over every holder and every agent's scope on the host; the holder unit
  carries none of them now, and gets `Slice=agentbus.slice`, `Delegate=yes` and `AGENTBUS_HOLDER_DELEGATED=1`,
  so a new build's holder builds `holder/self` and `holder/agents/…` itself (4d-1). A slice limit changed alone
  applies at `up`'s reload. `up` refuses to rewrite a running holder's unit written without `Slice=`/`Delegate=`
  (the same build key re-upped) and writes nothing: drain it or update to a new build. `holder-memory` reads
  the slice once it has memory files.
