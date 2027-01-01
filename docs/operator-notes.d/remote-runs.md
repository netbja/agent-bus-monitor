- **`agentbus run --cap --on <node>` runs the command on another machine** (remote-nodes R1; `internal/noderun`).
  A node is a `[nodes.<name>]` table of `config.toml` (`ssh`, `dir`), read whole or not at all. The host makes a
  commit of the worktree from a copy of its index, **with the index's own time** (git re-reads only files that are
  not older than it: a younger copy would hide an edit), sends what the node lacks, and the node's `agentbus node
  serve`, on `ssh`'s input and output, runs it under its own caps and slots. What bites:
  - exit 75 is "not run", or "the link was lost: result unknown"; 2 is a worktree that cannot be sent (submodule,
    Git LFS or another live git filter). Neither is the command's failure. Nothing is run again by itself;
  - the tree there has no history and one commit: a test that reads `git log` or `origin/dev` fails there,
    and one that commits needs a git identity in that account;
  - another protocol number is refused: `agentbus node check <name> --update` installs this one there, in
    `~/.local/bin`, which is looked in after the `PATH` of a command that `ssh` runs;
  - the host's caps that come from `auto` are not sent; one that a flag or the person set is, and the smaller wins;
  - only `LANG`, `LC_*`, `GOFLAGS`, `CGO_ENABLED`, `AGENTBUS_RELEASE_GATE` and the names in `run.env` go with the
    command, and no input;
  - a node's copy or worktree that no run used for 14 days is removed after the next run. Ignored files that a
    command made there stay from one run to the next;
  - the end of `ssh` is the end of the run: `node serve` reads its input all along. It catches `SIGPIPE`, or a cut
    would kill it before the command.

  The suite's node is this machine through a fake `ssh`; `AGENTBUS_TEST_SSHD=1` adds one test through a real `sshd` on
  127.0.0.1.
