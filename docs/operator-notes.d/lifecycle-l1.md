- **A machine keeps the files of one life of a project's name** (project-admin design §2.2 to §2.4, `internal/life`).
  The broker names the life, `{p}:project-id`, and this putting of it on a broker, `{p}:project-copy`; the machine's mark,
  `<state>/agentbus/<p>/life`, says which it serves. `up`, `start`, `resume`, `init`, `pop`, `reload`, `swap`, `restore`, the
  services and busmon's delete compare the two (`life.Here.Look`) before they start or move anything:
  - **the same life**: they go on. A life restored on another broker is the same one; its earlier copies stay in the mark.
  - **nothing here**: `up`, `start`, `resume`, `init` take the machine, and set files of unknown origin apart in
    `past/unknown-<time>/`; `pop`, `reload` and `swap` say `agentbus up <p>` first.
  - **another life**: refused, nothing done, `agentbus -p <p> past close <id>` named. A service stops for good, with exit 0;
    `agentbus health` says why.
  - **the broker cannot say**: refused. A service exits 1, so its manager tries again.
  - **A delete closes the life here**: its files go to `past/<id>/`, 0700, and `life.json` there lists the steps done; a stopped
    close goes on at the next one. From a machine that never served the life, only the keys go. While the mark holds an earlier
    copy nothing is erased, and the template, settings and backups stay.
  - **`agentbus past`** lists what earlier lives left on this machine; **`past close <id>`** ends one that was deleted elsewhere. It is
    the person's, who types the project's name; it needs a broker that answers, any one, to tell who asks. With `--url` that broker is asked about the life; the
    environment's still says who calls, so it must answer too. `roles.toml` denies
    `past`, and `past close` after a global option; the command refuses an agent whatever the spelling,
    and whatever runs under a holder of this host, whichever broker `REDIS_URL` names.
  - **The update**: `service restart` of the new build writes the first mark, from the broker of the unit's own settings. A machine
    that was off at the update needs one `agentbus up <p>`.
  - No new project may be named `logs`, `updates`, `codex-rules` or `reviewer-auth`, and no mission change `history`, `past`, `life`, `marks-dispatch` or `marks-missions`: those
    folders are Agent Bus's. A project that has one of the four names all the same keeps its run files where they are when its
    life closes: that folder holds every project's files, so only what bears its id or its name exactly moves.
