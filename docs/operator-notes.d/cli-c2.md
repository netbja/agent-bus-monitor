- **The project commands name their project on the command line** (project-admin design §7.2, §7.3): `create`,
  `up`, `down`, `restart` and `suspend` never take `AGENT_BUS_PROJECT`; `info` does. `namedForUp` and
  `namedForDown` (`namedproject.go`) put `-p` where the command reads its word: after `-p x up` the next word is a
  folder, never another project; every word is checked, wherever the options stand (an option of `up` that takes a
  value is known by its `Arg` in the help table). `up` gives bootstrap the project under `--project`, and a folder as a path: `new`,
  `recall` and `broker` are bootstrap's verbs. `create` (`createcmd.go`) is `start --save` without the `[start]` answer, plus the
  claim of the id: it starts nothing, the broker included, and never writes over a template, one that cannot be read
  included: `rolecfg.CreateTemplate` publishes it by a hard link, so an editor's late save is kept. It refuses `--url` and `--host`: `up` uses the environment's broker. Its claim comes before its template, so a run that stops is finished by the next one. `--dry-run` asks
  `life.Seen.Would`, whose refusals must stay `Go`'s (`TestWouldIsGoThatWritesNothing`). A project made by an older
  build, keys and no id, gets its id from its dispatcher, as with `up`.
  **Its deny rule is added at launch** (`rolecfg.CreateDenies`), to each role that holds the deny of `past`, not
  written in `roles.toml`: the shared list there is at `maxRules` (64), and an older agentbus that reads the file
  refuses a longer one whole. Raise the limit one release before a rule needs it.
  **A bare `suspend` still means every project**, with one line on stderr (`suspendBare`); step C5 refuses it.
  In `projects --json` and `info --json`, `project_id` is `""` for a project with no id and `null` when it could not
  be read; `info` says the same of its hosts, keys and past lives with `hosts_known`, `broker_keys` and `past_known`.
