- **`agentbus holder drain <project>` is one action the person starts, and it ends by itself** (dev-review step D2).
  It waits for the agents at work instead of skipping them; `--once` is the former single pass, with its table.
  - **First it makes sure of the services.** One drain per project on the host (`drain.lock` in the project's state
    directory; the second is refused, exit 2, naming the first one's pid). The holder of this build must answer: it
    starts it as `up` does. A dispatcher of this host's services on another build is restarted, once nothing it is
    replacing is under way (5 min at most), and must be ready within 60 s; one the person stopped stays stopped; one
    outside the services ends the drain. Any failure here closes nothing and prints what to run.
  - **Who may run it:** the person. An agent is refused by its variables, by a registered agent above the process, or
    by any holder of this host above it.
  - **Two obstacles need the person's yes, each for one terminal:** background work that cannot be read, and a
    conversation that cannot be resumed (no session recorded, or a client whose resume is not verified: every client
    but Claude Code). One question at the end, on a terminal (what was typed before it is dropped); else exit 3 and the command, with
    `--unknown-background <agent>=<terminal>` and `--new-conversation <agent>=<terminal>`. An agent that a move would
    put on an unknown profile is left whatever the yes.
  - **The updater's drain (`--approved`) is one pass and starts no service.** It leaves an agent whose conversation
    cannot be resumed on either yes; the ask says so, and master's daily report carries the person's command. A lock
    held by another drain is exit 3: no failure is counted.
  - **Ctrl-C, a hang-up and a closed pipe end it between two moves**, exit 3; a move past its close is finished. A
    SIGKILL in a move can leave one agent stopped: the next drain names it with its command. `updates.drain_timeout`
    kills the updater's drain that way.
  - **`drain.ndjson`** (0600, beside the lock) is the last run, one line per change of reason: an agent's background
    work is one reason, whatever programs start and end under it, so its line names those of the first look. Every agent of
    the project can write it: it holds no command, and each reader checks its names and makes the command itself. Of a
    record over 2 MiB, the first and the last MiB are read (drain-record-fixes).
