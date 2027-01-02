# What busmon reads and writes outside the bus, and what it becomes in a service mode

- Step S0, first half, of [the three modes](2027-01-02-server-mode-design.md) (§6). A list and proposals; no code. The other half is [the list for `agentbus`'s own commands](2027-01-02-server-mode-agentbus-files.md).
- Base: `44593faa`. How the list was made, so that it can be made again:
  - every call in `cmd/busmon`, tests aside, to `os` file functions, `filepath.Glob/WalkDir`, `exec`, `syscall`, and to this repository's packages that touch the disk (`config`, `rolecfg`, `service`,
    `history`, `backup`, `notify`, `quota`, `trust`, `filepick`, `mission`, `personmem`, `projfiles`, `codeintel`, `holder`), by `git grep`;
  - one run under `strace` of about 25 s: an empty project on a throwaway Redis, every tab and most F pages opened. It added three things that the grep had not shown me: the quota readers open each client's own folder,
    `drain.lock` and `config.toml` are read about twice a second, and `systemctl --user` is asked at the start.
- Not run: a real team, the native broker, a real second account for busmon itself.

## 1. In short

**Nothing that busmon does today has to disappear.** Four things change for the person (§4), and one rule is new (§2). Sorted by what each access becomes:

| Way | Meaning | How many of §3's 31 rows |
|---|---|---|
| **own** | the person's own file or program: as today | 8 |
| **read** | a folder of the team that people may read | 8 |
| **as the team** | through the team's door (spec §6, point 2) | 11 |
| **the broker** | a question to it: when its last backup was made | 1 |
| **terminal** | through the same door, with the holder's frames (spec §6, point 3) | 2 |
| **gone** | leaves with Redis, before any service mode | 1 |

## 2. The rule this list brings: busmon runs nothing that the team wrote

In a service mode the person's uid is the proof of a yes. So whoever makes busmon, or anything else, run a program *as the person* has the yes. Today it does not matter, all being one account. There it does, and the team can write:

- a repository's `.git/config`, which can name programs (`core.fsmonitor`, filters, an ssh command). Git refuses a repository of another account for that reason: `detected dubious ownership` **[probe]**.
  The refusal can be lifted with `-c safe.directory=…` **[probe]**. **It must not be**: git in the team's repositories runs as the team;
- the team's `config.toml`: `backup.after_command`, `sound.file.*`, and any later key that names a program or a file;
- a link in a folder that people may read, which leads busmon to open one of the person's own files.

So: in a service mode busmon takes from the team's files **text to show, never a program, an argument or a path to follow**; it opens them without following links; and a backup, an update or a git command runs as the team. A deletion is the person's own request to the broker, then the team's clean-up (spec §6). A test
puts a program in each of these places, as the team, and looks for it under the person's uid.

## 3. The list

Paths are classic's: `C` is `~/.config/agentbus`, `S` is `~/.local/state/agentbus`, `D` is `~/.local/share/agentbus`, `K` is `~/.cache/agentbus`.

| # | What | Where | Read or written by | In a service mode |
|---|---|---|---|---|
| 1 | what busmon remembers: last project, snoozes, seen, tour, drafts | `K/busmon/*` | `localcache.go`, `lastused.go`, `tour.go` | **own** |
| 2 | latest versions of agentbus and codex | `K`, and the network | `update.go`, `codexrelease.go` | **own** |
| 3 | sounds | players on `PATH`, `K` | `sound.go` | **own**; a sound's file is the person's setting, never the team's |
| 4 | clipboard, browser, `notify-send`, theme | the person's desktop | `clipimage.go`, `openurl.go`, `notify_setup.go` | **own**. Over SSH they are the server's, as today |
| 5 | settings of busmon alone: theme, chat, sounds, waiting… | `C/config.toml`, `C/busmon.toml` | `settings*.go`, `theme_toggle.go`, `palette.go` | **own**, in the person's file. About 37 of the registry's 200 keys, by their `ReadBy` |
| 6 | who asks: busmon's own ancestry and variables | `/proc`, its own environment | `agentcaller` | **own** |
| 7 | a process's name; a service's start | `/proc/<pid>/comm`, `stat`, `cmdline` | `agentusage.go`, `services_cards.go` | **own**: readable across accounts **[probe]** |
| 8 | binaries beside busmon | `agentbus version`, `EvalSymlinks` | `aclsync.go`, `drain.go`, `pick.go`, `switchproj.go` | **own**: root's, in `/usr/local/bin` |
| 9 | settings of the team: the other 163 or so, shown | `C/config.toml` | `settings*.go`, `delivery.go`, `wip.go`, `quota_table.go`, `codeintel_settings.go`, `termpreview.go` | **read** |
| 10 | the same, changed | `config.SetAsPerson` and its like | the same pages | **as the team** (`agentbus config set`) |
| 11 | project templates, listed | `C/projects/*.toml` | `pick.go`, `projects_admin.go`, `trust_foryou.go`, `switchproj.go` | **read** |
| 12 | a template's delivery base, changed | the same, and the offers' file | `deliverybase*.go` | **as the team** |
| 13 | a service's environment file | `C/services/<p>.env` | `quota_table.go`, `main.go` (removed with the project) | **as the team**: it may hold a password, so never readable |
| 14 | notification targets | `C/notify.toml`, `S/notify-last.json` | `notify_setup.go`, `settings_notify*.go` | **as the team**: it holds a topic, a token, a webhook |
| 15 | the state of a project's run, of a drain | `S/<p>/run.json`, `drain.ndjson`, `drain.lock` | `team_start.go`, `drain.go` | **read**. Asked about twice a second, so not through a command |
| 16 | the archive of history | `S/<p>/history` | `history_page.go` | **read** |
| 17 | the services' logs | `S/logs`, `S/<p>/*.log` | `services_log.go`, `services_cards.go`, `sleep.go` | **read** |
| 18 | backups, listed, with the last run | `D/backups`, `S/backup-last.json` | `settings_backup.go` | **asked of the broker**, a list: the keeper makes them and owns them |
| 19 | the backup folder, made | `backup.dir` | `settings_backup.go` | **as the team** |
| 20 | the project's files, as names, for `@` | the checkout, its worktrees | `compose_at_popup.go`, `filepick` | **read**, links not followed out of it |
| 21 | the plans and the idea notes | `docs/plans/*.json`, `docs/memory/` of the checkout | `releases.go`, `work_ideas.go` | **read** |
| 22 | git: worktrees, diffs, tags, remote | `git` in the checkout | `worktree_git.go`, `worktree_overlay.go`, `releases.go`, `baseoffer`, `work_ideas.go` | **as the team** (§2). It needs one new command that only reads |
| 23 | code intelligence: pins, programs installed, its badge | `D/code-intel` | `lsp_badge.go`, `codeintel_ask.go` | **read** |
| 24 | the folders that a client trusts | `~/.claude.json`, `~/.codex/config.toml` | `trust_foryou.go` | **as the team**: the team's sign-in files stay 0600 |
| 25 | quotas | each client's own folder, sign-in included | `quotaprovider_settings.go`, `quota` | **as the team**. Read by the person, they would be **the person's own quotas, not the team's**, and nothing would look wrong |
| 26 | the person's memory: shown, added to, edited | `D/memory/person`, `git`, `$EDITOR` | `memory_page.go`, `memory_actions.go` | **as the team**, since the agents read it. Edited in a copy of the person's, then handed back |
| 27 | commands on the team: `up`, `service restart/start`, `suspend`, `resume`, `holder drain`, `acl`, `backup`, deletion of a project's files | `agentbus …`, `projfiles` | `pick.go`, `services_restart.go`, `sleep.go`, `drain.go`, `main.go`, `projects_delete.go` | **as the team**. Their logs follow row 17 |
| 28 | the system's services | `systemctl --user` | `projects_admin.go`, `main.go` | **as the team**: the person's own manager answers *none*, which is wrong and not an error |
| 29 | an agent's screen, its state, its resources | the holder's socket | `hostfacts.go`, `termpreview.go`, `services_holders.go`, `about.go` | **terminal** |
| 30 | typing in an agent's terminal | `agentbus attach` | `termpreview.go` | **terminal** |
| 31 | Redis's container, its log, its page | `docker` or `podman` | `services_cards.go`, `redis_page.go`, `aclsync*.go` | **gone** |

One thing crosses the other way:

| | Classic | In a service mode |
|---|---|---|
| a pasted image; a file of the person's home named with `@` | busmon writes `K/attachments/*` 0600, or names the path, and the agent opens it | **the agent cannot open it.** busmon hands the bytes to the door (`attachment-add`) and the message names the copy. 20 MiB at most, as for a pasted image today; asked before a file of the person's leaves their home |

## 4. What changes for the person

1. **Pasted images and files named with `@`** are copied to the team, not merely named. The person sees the copy's path.
2. **Desktop notices.** The dispatcher sends them itself (`notify-send`) and the team has no desktop: they would be lost without a word. busmon shows them while it is open; otherwise a phone target (ntfy, webhook) is needed. `server check` says it
   when none is set.
3. **Settings are in two places**: the person's for what only busmon uses, the team's for the rest. Shift+C shows both as today, and says `yours` or `the team's`.
4. **The person's memory is one for the installation.** With several people, it is the team's memory of all of them: to be decided before a second person is added.

Three of these would have failed **silently**: quotas (25), services (28) and desktop notices. Each gets an acceptance test that fails on a wrong answer, not on an error.

## 5. What it means for the order of work

- **New acts of the door**: `git`, `attachment-add`, and `facts`, which gives rows 14, 24, 25 and 28 in a single answer, asked at most every few seconds.
- **The team's folders**: `config`, `state` and the checkouts are 0750 with the group `agentbus-people`, the files with a secret 0600. Today busmon and the services make their folders 0700 (`localcache.go`, `settings_backup.go`, `sleep.go`), so each maker takes its mode from one place.
- **`config.toml` in two** is the widest change: every `config.Load(config.Path(…))` in busmon, 12 places, and every writer beside them, must say which of the two it wants. In classic both are the same file, so that change can be made and tested alone, first, with no service mode at all.
- So S3 is bigger than the spec's r2 let think. Proposed: **S3a** settings in two, in classic; **S3b** rows 9 to 28; **S3c** terminals and attachments.
