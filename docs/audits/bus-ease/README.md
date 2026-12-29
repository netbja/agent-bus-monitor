# bus-ease: the same scenario on each client

The measure of [bus-ease §4](../../superpowers/specs/2026-12-28-bus-ease-design.md): one scenario, five
clients, three runs each, before and after. Not a product command. **A run spends each client's own
quota**, so `run` launches nothing without `--spend`.

```bash
R=/data/projects/agent-bus-monitor/roles.toml        # each client at the model of its role
go run docs/audits/bus-ease/run.go plan --roles $R   # what would be launched; launches nothing
go run docs/audits/bus-ease/run.go run --spend --roles $R --tree <checkout to measure> \
    --out <new folder> --quota-project <a live project> [--clients codex,grok] [--runs 3]
go run docs/audits/bus-ease/run.go report <folder>/results.jsonl ...
```

"Before" and "after" use the same script: only `--tree` changes. The agentbus and the `agent-bus` skill
of that checkout are the ones measured. Commit the script's files unchanged between the two.

## One run

A disposable broker (`agentbus run --cap --test-broker`), project and repository. Before the client
starts, other agents have sent it three messages: a tracked request (correct one line of a file; the
reply must also say who another task waits on), a peer's question, and a review of a commit with one
planted defect, over 600 bytes. The client gets a role text (`role.md`) and the dispatcher's wake line,
in its non-interactive mode, and nobody helps it.

## What is counted

| Column | From |
|---|---|
| success, missing | the broker and the repository at the end: request accepted and done, the line committed, the reply naming who the other task waits on, the question answered on its thread, `reject` on the commit given, one more drain after the request is done |
| requests | the client's log, for Claude Code and Codex; `unknown` for Kimi, Grok and agy |
| bus calls, errors, exit 64 | a wrapper named `agentbus`, first in PATH: the verb and the exit code. 64 (an empty wait, or a usage error) is apart, not an error |
| piped, by | the shell calls that pipe an agentbus verb, and the filter's name, read from the parent shell's command line; Linux only |

Each client's shells are set to find the wrapper before any other agentbus, whatever the person's profile
puts first; when one of them does not, the client is not started. The run's broker is in the client's
environment too, so a call that misses the wrapper stays on the disposable broker.

The wrapper keeps names and numbers, no word of a command. A run that fails, is stopped at its limit
(`--limit`, 15 minutes) or did not start is a line of the results like the others. No average is made.

No run starts when a window of the client's provider is 75 % used (`agentbus budget`, read before each
run). A provider whose use is not known, or was read over 30 minutes ago, starts only with `--quota-unknown-ok`.

## Limits

- The clients' non-interactive modes are not the terminals the team works in: there is no hook, no
  second wake, and the clients' own permission checks may refuse where a person would have been asked.
- Claude Code runs without the person's settings (`--setting-sources project`). The other clients have
  no such option in use here: their own configuration applies.
- `<folder>/<client>-<n>.log` is the client's whole output. Read it before you commit it anywhere.
- A client that calls another agentbus by its full path is not counted; when it leaves a trace on the
  broker and no counted call, the counts say `unknown`.
