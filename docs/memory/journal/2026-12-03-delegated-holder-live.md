---
id: 2026-12-03-delegated-holder-live
project: agent-bus-monitor
scope: project
kind: journal
status: active
created: 2026-12-03
last_verified: 2026-12-03
author: coder2
confidence: verified
---
# Checkpoint: the delegated holder, read live on this host (resource-limits-live)

Read only, on 2026-12-03: no restart, drain or setting change. Host: Fedora 45, kernel
7.3.6-300.fc45, systemd 262.2, cgroup v2, 62.5 GiB RAM (`MemTotal 65499984 kB`); the user manager
delegates `cpu io memory pids`. The settings were all at their defaults (`agentbus config`).

## Observed checkpoint

- **One holder unit** for the project, the release build v0.35.0-2-gaf348865 (binary under
  `~/.local/share/agentbus/holder/v0.35.0.2.gaf348865.af3488658bd8.c28033924d/`), started
  2026-12-01 14:11:22 CET, never restarted. No stale second holder.
- **The tree is spec §12.1's**: `agentbus.slice` → the service → `holder/self` (the holder pid
  only) and `holder/agents/<project>.<role>.<term>` (10 terminals), each with a `client` leaf and,
  under `agentbus run --cap`, a `cmd-<pid>` sibling. This shell's own cgroup is
  `…/holder/agents/agent-bus-monitor.coder2.t6/client`.
- **Cap A sits on the slice, not on the unit** (§12.3): the slice holds 70 %, 60 % and 4G; the
  unit itself is unlimited.
- **`holder/self` = 2G** (`limits.holder_self_max`), using 149 MiB (peak 182 MiB), no event.
- **Cap B = 30 % of RAM** (20121591808 bytes), swap 2G, identical on all 10 terminals; `client`
  has no limit of its own. **Cap C**: `cmd-64207` (an `agentbus run --cap` of this agent) has
  `memory.max` 8589934592 (8G, `limits.command_memory`).

`systemctl --user show` (named properties only, so no `Environment=` is printed):

```
$ systemctl --user show agentbus-holder.agent-bus-monitor.v0.35.0.2.gaf348865.af3488658bd8.c28033924d.service \
    -p Id,ActiveState,SubState,MainPID,ControlGroup,Delegate,DelegateControllers,MemoryAccounting,MemoryMax,MemoryHigh,MemorySwapMax,MemoryCurrent,MemoryPeak,TasksMax,OOMPolicy,Restart,Slice,ExecMainStartTimestamp,NRestarts
Id=agentbus-holder.agent-bus-monitor.v0.35.0.2.gaf348865.af3488658bd8.c28033924d.service
ActiveState=active
SubState=running
Restart=on-failure
MainPID=45232
NRestarts=0
OOMPolicy=continue
ExecMainStartTimestamp=Tue 2026-12-01 14:11:22 CET
Slice=agentbus.slice
ControlGroup=/user.slice/user-1000.slice/user@1000.service/agentbus.slice/agentbus-holder.agent-bus-monitor.v0.35.0.2.gaf348865.af3488658bd8.c28033924d.service
MemoryCurrent=37799505920
MemoryPeak=40245641216
Delegate=yes
DelegateControllers=cpu cpuset io memory pids
MemoryAccounting=yes
MemoryHigh=infinity
MemoryMax=infinity
MemorySwapMax=infinity
TasksMax=76541

$ systemctl --user show agentbus.slice -p Id,MemoryMax,MemoryHigh,MemorySwapMax,MemoryCurrent,ControlGroup
Id=agentbus.slice
ControlGroup=/user.slice/user-1000.slice/user@1000.service/agentbus.slice
MemoryCurrent=37800431616
MemoryHigh=40243187712
MemoryMax=46950387712
MemorySwapMax=4294967296
```

`memory.max`, with `C=/sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/agentbus.slice/agentbus-holder.agent-bus-monitor.v0.35.0.2.gaf348865.af3488658bd8.c28033924d.service`:

```
$ cat $C/holder/self/memory.max
2147483648
$ cat $C/holder/self/cgroup.procs
45232
$ cat $C/holder/agents/agent-bus-monitor.coder2.t6/memory.max
20121591808
$ cat $C/holder/agents/agent-bus-monitor.coder2.t6/memory.swap.max
2147483648
$ cat $C/holder/agents/agent-bus-monitor.coder2.t6/client/memory.max
max
$ cat $C/holder/agents/memory.max $C/holder/memory.max
max
max
```

## Findings to show the person (nothing was changed)

1. **coder's terminal reached its cap B.** `agent-bus-monitor.coder.t3`: `memory.peak`
   20121657344 (the cap), `memory.events` `max 21430`, `oom_kill 0`. The kernel reclaimed rather
   than killed; cap B worked as designed. Its current use is 10.3 GiB. That every `max` event on the
   slice (21430) is coder's says no other terminal reached its cap.
2. **The whole bus runs against the slice's soft limit.** The slice uses 35.2 GiB (peak 37.5 GiB)
   for a `MemoryHigh` of 37.5 GiB (60 %), and `memory.events` counts `high 164476`: the kernel has
   throttled the agents by reclaim that often since the slice was created. `oom_kill 0` everywhere.
   Raising `limits.holder_memory_high`, or running fewer terminals, is the person's choice.
3. **Cap B is oversubscribed by design**: 10 terminals × 30 % = 300 % of RAM. The slice's 70 %
   (43.7 GiB) is the real bound on all of them together; per-terminal peaks reached 13.5 GiB
   (foureyes), 10.8 GiB (coder2), 8.7 GiB (reviewer-codex).
4. **Two docs terminals are live**: `docs.t7` (its client up 35 h) and `docs.t13` (up 1.8 h),
   each with a `claude` process. Whether t7 is a leftover is for master or the person to judge.

## Evidence

- The readings above, from this host on 2026-12-03, against the layout of
  [agent-resource-limits §12](../../superpowers/specs/2026-11-25-agent-resource-limits-design.md)
  and the settings registry `config/keys.go`.

## Limits / what would invalidate it

A reading of one moment on one host: a holder restart, a new build, `agentbus up` with another
setting, or another RAM size changes every number. Read the files again before relying on them.
