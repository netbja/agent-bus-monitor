# External agents: one way in, from this machine or another

Status: agreed by the person on 2027-01-01 (§10), for review. Task `external-agents-spec`. Base read: `99c33263` (dev). Nothing of it is built.
Asked by the person on 2027-01-01: the agents that agentbus did not start (Timon, on the laptop) and those reached over SSH are one case, allowed
simply and safely from agentbus and busmon's settings. **[measured]** is a trial of §9; **[code]** was read.

It replaces the gate of [remote-nodes](2026-12-31-remote-nodes-design.md) §5.2, brings forward a part of the paired devices of
[native-broker](2026-12-23-native-broker-design.md) §12, and replaces the declaration, the registration and the review questions of
[external-wake](2026-11-25-external-agent-wake-design.md) (§2, §4, Q2, Q3). That spec's wake command (§3) stays, for later.

## 1. The short version

- **The person allows an agent by name.** `agentbus external add timon`, or a key in busmon. That makes a **pass**: one private file, its own key.
- **The agent connects to `127.0.0.1` with its pass.** On the laptop the broker listens there. On another machine, an SSH forward leads there. The
  agent's side is the same in both cases, and so is the check.
- **With nobody allowed, there is no port.** Nothing is opened until the first `add`, and it closes with the last `remove`.
- **The broker knows who speaks**, whatever the agent's environment says, and lets it write as itself only. It is never the person: no yes, no
  verdict, no delivery, no merge.
- **Timon is reconnected by step E1 alone**, with nothing to change in Timon.

## 2. Why Timon lost the bus

- Timon 0.1.18 starts each agent behind a fence of its own. By default its filter refuses every Unix socket, which the native broker uses
  **[code]** (`unixSockets`, default `deny`, `orchestrator/src/config/schema.ts:199`; `native/timon-fence/timon-fence.c:189-215`; tag `v0.1.18`).
- It does not limit TCP: the fence asks the kernel for no network rule (`handled_access_net = 0`, line 844) and makes no network namespace (line 342).
  So Redis on `localhost` worked.
- **Reproduced [measured]**: that launcher, built from that tag, in front of today's `agentbus`, gives the person's error word for word. The same
  command with a pass goes through.
- Timon has an exception for one agent (Settings, mission isolation, exceptions, "Unix sockets allowed"). It works without a line of code here, but
  opens every socket to that agent, Docker's and the SSH agent's included. It is a stopgap for the person to judge, not the answer.

## 3. What was weighed

| | Verdict |
|---|---|
| **TCP on loopback, TLS 1.3 with a key for each side, from Go's `crypto/tls`** | **Taken.** No dependency. Same wire and same operations as today |
| The same, with a secret token in the request | No. The agent would send its secret to whoever holds the port, and on another machine that can be another account. A pass proves itself without sending its key, and costs the person the same: one file |
| The sockets opened in the agent's own sandbox | No. It opens Docker too, and each product has its own setting |
| Go's `net/rpc`, gRPC | No. They replace a wire that exists and works, and decide nothing about who may write |
| NATS, `memberlist`, Raft | No. They spread data over several machines. Here one broker owns the data, and the agents only need to reach it |
| `tsnet` (Tailscale inside the program) | No. A large dependency and an account elsewhere. A person who has Tailscale can already give its address to SSH |
| An MCP server over HTTP | Not now. Another protocol for the same operations. It could sit on this entry later |

So Go's answer to "distributed" is small here: one static binary on each side, and its standard TLS.

## 4. The pass

`agentbus external add timon` makes two things:

| | Where | Holds |
|---|---|---|
| the permission | `<broker dir>/externals.json`, 0600 | name, projects, right, the **public** key, the day, the machine; the broker's own key and port beside it |
| the pass | `~/.config/agentbus/passes/timon.json`, 0600 | name, address, the broker's public key, the agent's **private** key |

- Keys are Ed25519, in self-signed certificates used as envelopes. Each side accepts exactly the key it knows: no authority, no name check, no expiry.
  TLS 1.3 only, no session tickets.
- **Found by itself:** with `AGENT_BUS_AGENT=timon` and a pass of that name, agentbus uses it, always, and not only after a refusal. `AGENT_BUS_PASS=<file>`
  names one elsewhere, and who it is for when `AGENT_BUS_AGENT` is not set, for a sandbox that closes the home folder. Timon's ordinary fence leaves it readable **[code]**; its strict one, for other accounts, does not.
- With a pass, a project exists because the broker says so: `bus/nativehost.go` looks for no file, which another machine does not have.
- **The port** is free, chosen at the first `add` and kept. Taken by another program at a later start: the broker serves its Unix socket as usual, and the
  health check says which external agents are cut. An impostor on that port gets nothing: the client refuses its key before it sends a request **[measured]**.
- A name is refused if it is a role of the project, an observer, or reserved (the person's, the system's).
- `remove` forgets the key, ends the open connections at once and deletes the local pass. `add` on a name that exists is refused; `add --replace` makes a new key, with the right and projects of that command.
- Backups never hold `externals.json` or a pass.

Only the person adds, changes or removes: an operation on the Unix socket, under the check of the calling process that PR 1456 is adding for a typed yes. In a
terminal or in busmon; refused to an agent.

## 5. The gate

It is in the broker, between a TLS connection and the project. It applies to these connections only: nothing changes on the Unix socket.

**Two rights**, no finer setting:

| Right | It can |
|---|---|
| `read` | read its projects |
| `take part` (default) | also send messages, reports and notices, send and accept requests, ask questions, add ideas |

What `take part` may write, from what the CLI really sends **[measured]**. Anything else is refused:

| Record | Allowed when |
|---|---|
| `cmd`, `status`, `report`, `notify` (append) | the author (`from` or `agent`) is this agent; no `human`, no `typed`. `needs` only to an agent that has declared itself here, never to the person, nor to nobody: that is an ask |
| `agents`, `handoff` | its own field |
| its reader in `cmd`, `receiver:<it>` | its own |
| `board` | a new request from it, with no priority, whose id is that of the message sent in the same change; or one addressed to it, of which it changes only what accepting, reviewing, blocking and finishing change |
| `asks` | its own ask; an answer is refused, unless it is carried from its open ask to the same question (title and context included) of the ask that replaces it. No question to install, to promote or to check a plan's task |
| `ideas` | a new idea of its own; no decision on one |

For every record: a field is written in the one form `broker.Join` gives, and any other is refused, since the broker would write the same field
under a form that a rule does not know. A value is of the kind its reader expects, and a field that is not listed is refused.

- **Never, whatever the right:** a record of `bus.PersonOnly`, a verdict or a gate, `plan`, `mergequeue`, `missionops`, a service's record; `save`, `restore`,
  `export`, `create`, `delete`, and a hello for no project.
- The list is **what is allowed**. A record added to agentbus tomorrow is closed to external agents until somebody opens it, and a test fails on a kind
  that is in neither list.
- **No peer process, so never the person.** Over TCP the kernel names nobody, and PR 1456 refuses a yes from a caller it cannot name. An SSH tunnel to
  the Unix socket is refused a yes for the same reason.
- `hello`'s answer gains `agent` (additive). `internal/agentcaller` asks it first: with a name, the caller is that agent. It no longer has to read
  the other projects, which the gate refuses.
- The board check reads the request and writes in the same change, guarded on what was read.
- Its own limits, apart from the team's: 32 connections, 8 for one agent, 5 s for the handshake, 1 MiB for a request.
- A refusal names the rule and the remedy. Each `add`, `change`, `remove` and refused write is a line of the audit. Refused writes are counted, one line a minute.

**What it does not promise.** A process of the person's own account can read a pass or edit `externals.json`, as it can already write as any agent on the Unix
socket. The gate holds what runs inside a sandbox or on another machine.

## 6. Another machine

The agent there uses the same pass, on its own `127.0.0.1`. What leads to the laptop is one SSH link, held by the laptop:

```
laptop                                             box
 broker ── 127.0.0.1:P  ◄──── ssh -N -R ────  127.0.0.1:P ◄── agentbus (pass) ◄── the agent
```

`agentbus external add kimi --ssh me@box`:

0. takes an SSH address, or the name of a machine that `agentbus node add` already knows (`--ssh box`);
1. checks `agentbus` and its protocol there;
2. makes the pass and hands it over through SSH's input to `agentbus external receive`, which writes it 0600. It is never an argument, nor kept here;
3. prints the line for the other machine's `authorized_keys`, for a key of its own, as `agentbus node add` does:

   ```
   restrict,port-forwarding,permitlisten="127.0.0.1:P",permitopen="127.0.0.1:1",command="false" ssh-ed25519 …
   ```

   That key opens this one port and nothing else: no shell, no other port, no way back **[measured]**;
4. holds the link: three missed answers and it is made again, after 1, 2, 5, then 10 minutes. One link for each machine, whatever the number of its agents.

- The laptop calls out, so it opens no port to the network and works behind any router. The other accounts of `box` can reach port `P` there, and get
  nothing without a pass.
- **When the broker is the far one** (the team on a server, the agent on the laptop), the agent's machine runs `ssh -N -L`: same pass, and `add --print-ssh`
  writes the command. No agentbus service holds that one.
- **A tests machine gains nothing.** `[nodes.<name>]` and its key stay as they are: trust goes from the laptop to the node there, and the other way here.
- **Remote agents that agentbus starts** (remote-nodes, step A) use this gate instead of one of their own in `agentbus node agent`: the launch makes a pass for the
  run and removes it at the end. The rest of that §5 stands, as does the person's choice to decide on step A later. Its rights for a coder are a third list, written then.
- **No address on the network here.** TLS would allow it: one setting later, if SSH is not enough. Not proposed now.

## 7. What the person sees

**In a terminal**

```
$ agentbus external add timon
timon may take part in agent-bus-monitor, from this machine.
Pass: ~/.config/agentbus/passes/timon.json. Start it with AGENT_BUS_AGENT=timon.

$ agentbus external list
NAME   PROJECTS            RIGHT      FROM          LAST SEEN
timon  agent-bus-monitor   take part  this machine  2 min ago
kimi   agent-bus-monitor   read       me@box        link down, next try in 4 min
```

`--read` for the other right, `--project a --project b` for several projects; without it, the current one. `list --json` for a program. `--host` and `--url` are refused:
it acts on this machine's broker.

**In busmon**, Shift+C, a group of its own:

```
 External agents                                      2 allowed
   timon   take part   this machine    seen 2 min ago
   kimi    read        me@box          link down, next try in 4 min
   + Allow an agent…

 a allow   Enter right and projects   t test   x remove
```

- `a` asks three things on one page: the name, where it runs (this machine, or an SSH address), the right. The project is the current one.
- `t` connects with the pass, through the SSH link for another machine, and says what answered. `x` asks once.
- On the Board and in Chat, an external agent has the mark `ext` beside its name.

**In the refusal itself**, which is where the person looks first. Today: `this process may not open …/broker.sock (a sandbox?)`. With this:

```
timon cannot open the bus: its sandbox refuses Unix sockets.
In your own terminal: agentbus external add timon
```

## 8. Order of work

One PR a step, into `dev`, each with its tests.

| Step | What | Done when |
|---|---|---|
| **E1** | the pass, the entry, the gate, the client, `external add/list/remove` for this machine, the refusal's text | Timon works on the person's laptop |
| E2 | busmon's group, the `ext` mark, the health check | the same done without a terminal |
| E3 | `--ssh`, `receive`, the link and its retries | an agent on another machine, an hour of cuts, no message lost |
| stop | | |
| later | waking an external agent (external-wake §3): until then it reads its messages when it looks; step A; an address on the network | the person asks |

E1 comes after PR 1456, whose check it uses. A project still on Redis has no such entry: `an external agent needs the native broker`.

**Tests that decide**

| Case | Wanted |
|---|---|
| a real process under a filter that refuses `AF_UNIX`, home read-only | every verb of §5 works |
| as `timon`: `from` another agent, `human`, `typed`, each `PersonOnly` record, a verdict, an `answer`, `plan load`, `deliver`, a request between two others | refused by the **broker**, with requests written by hand, not through the CLI |
| each kind of `bus/keykinds.go` | allowed or closed, never unlisted |
| no pass, another key, a removed key, the key of another project, TLS 1.2 | refused, before any request is read |
| another server on the port | the client sends no request |
| `remove` while it waits in `subscribe` | cut at once |
| a refused pass | said at once: the trial's client looked for the broker for 5 s, as for one that restarts |
| nobody allowed; the last removed | no port open |
| 32 silent connections | the team's Unix socket is not slowed |
| `agentbus` and broker of different builds | as on the Unix socket |

## 9. Trials, 2027-01-01

In a cloud container (Linux 6.18, Landlock ABI 7, Go 1.27.5, OpenSSH 9.6). A throwaway TLS entry in front of the real `agentbus broker run`, and `agentbus`
changed only in how it connects. No gate: what an agent writes was recorded, not filtered. Timon's launcher ran with a policy written by hand on its format (home read-only,
Unix sockets denied), not by Timon. Nothing was tried on macOS, on the person's laptop or over a real network.

| | Result |
|---|---|
| `status`, today's build, behind Timon's launcher | `this process may not open … (a sandbox?) … permission denied` |
| `status`, `cmd`, `reply`, `report`, `notify`, `subscribe --drain`, `request send/accept/block/done`, `idea add`, `agents`, `board`, with a pass, behind it | all work |
| `ask` | not recorded: my question file was wrong. Its records are to be read in E1 |
| connection and hello | Unix 0.45 ms, pass 2.6 ms, pass through SSH on one machine 50 ms |
| a read on an open connection | 0.18 ms, 0.34 ms, 1.1 ms |
| another key; another server on the port | refused; refused, no request sent |
| the SSH key of §6: another port, a command, `-L` | each refused |

The 50 ms through SSH were not explained. They come once for each command, which is acceptable, and E3 should look at them.

**Not solved:** a client whose own sandbox refuses TCP as well (Codex without `network_access`, Claude Code's Bash sandbox: native-broker §8). They refused Redis
too, and ask for an approval as today.

## 10. Decided by the person, 2027-01-01

1. **This design, and E1 at once: yes.** Coded after PR 1456.
2. **`take part` by default: yes.** `read` is one key away.
