- **`agentbus broker run` is the native broker, and nothing uses it yet** (native-broker step 3): every project
  stays on Redis. It serves `<data home>/agentbus/broker/` (0700, one `<project>.db` each) on `broker.sock`, holds
  `broker.lock` while it runs, and makes no project. Two brokers on one directory, a directory open to others, or one
  on a network disk are refused with the reason. A `.db` file is the broker's alone: never open it for writing beside it.
  In Codex's read-only sandbox and in Claude Code's the socket is refused, as Redis's port is today.
