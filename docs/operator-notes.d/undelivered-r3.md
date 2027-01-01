- **A dispatch or missions service that an install left on the old build restarts by itself once its project is
  quiet** (undelivered-role R3). At every tick (5 minutes), whatever `updates.auto` and `updates.window` say, the
  updater runs the installed `agentbus update --services`, which compares what runs with what is installed: any
  install path is covered. It is refused to an agent, and touches no holder, agent or broker.
  - **Postponed**, asked again at the next tick, for that project alone: an agent `working` or whose status changed
    less than 10 minutes ago, a mission `checking` or `integrating`, a role that the dispatcher began to start less
    than 2 minutes ago (the automatic update waits for this one too), a project that cannot be read, or a broker that is not
    ready. **Failed**: not green in 60 s. It is kept and not tried again for that build; there is no rollback.
  - **The broker comes first.** With `broker.acl = "on"`, `<state>/agentbus/acl-synced` must hold the SHA-256 of this
    build's `acl want --json`. Written by whoever saw it as admin: `acl check` with no rule missing, `acl sync`,
    `acl on`, `agentbus update`, `setup.sh`'s broker step. No file, after the first install of R3, means postponed
    until one `agentbus acl check`. On the native broker, that broker must run the installed build; `setup.sh` does not
    restart it: `agentbus broker restart`.
  - `<state>/agentbus/updates/auto.json` keeps each one in `services.<project>.<kind>`: build, `postponed` or
    `failed`, reason, since. One on the installed build has no entry.
  - **Health `service-build`**, master's, warns while the builds differ, or the restart failed, with both builds, the
    reason and the restart by hand. It wakes master once per service and build, one hour after the installed file's time
    (mark `service-build:<kind>` in `{p}:quota`), never the person,
    and nobody while the project is paused. It is apart from `services`, whose warning
    may make sentinel restart one. busmon's F5 lists it; no screen changes.
  - **Once per host:** an updater that runs since before R3 has the old loop: restart `agentbus-updater` by hand. A
    developer build's updater now stays, for this step alone. With `services.manager = none` there is no updater:
    health says it, and the restart is by hand.
