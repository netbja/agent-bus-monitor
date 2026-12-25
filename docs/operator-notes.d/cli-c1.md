- **`agentbus --url` (`-u`) names one call's broker** (project-admin design §7.1), over `REDIS_URL`. It is
  passed to `bus.Connect` as its host and never put in the environment, which `up`, `start` and `resume`
  copy into the services' files (`service.CollectEnv`); `up` and `start` refuse it, an `up` relayed to a dispatcher started with `--url` included. The check of who calls
  (`agentcaller.Ancestor`) keeps reading the environment's broker, where the caller is registered. The guards
  that hold for `--host` hold for it: the Codex rules audit, the deliver denies, the notifications commands.
  Refused before any connection, exit 2: `--host` with `--url` or with `REDIS_URL` set, an empty `--project`,
  `--host` or `--url`, two different ones, an unknown option before the command, an unknown command.
  So is `--url` for a command that reads the environment's broker or none: `acl`, `check holder-restart`,
  `roles` (`doctor` and `adopt` take it) and the internal commands. `resume` of a
  suspended project and `resume --all` refuse it too, exit 2, and change nothing: the services and agents they
  start use the environment's broker. A resume that lifts a plain pause takes it.
  **busmon follows the same rule** (`cli.SetGlobal`, `cli.CheckBroker`): no value, or two different ones, for
  `--project`, `--host` or `--url` is refused, exit 2, and no refusal prints a URL. It still sets `REDIS_URL`
  from `--url`, for the busmon that a project switch starts.
  A `--url` must hold `://`: `unix:/path`, which `REDIS_URL` takes, is refused, since it would be read as a host
  name. An unknown word is shown only up to its first `:`, `=` or `@`. With `broker.acl` on, the broker of
  `--url` is sent the ACL user's password, as any broker the command reaches is: name only one you trust.
