# The forge watch: a change on the forge is seen within about a minute

Status: r4, not built: built after the native broker's five PRs (§8). Asked by master `1798634070668-0`, from the person's
directive of 2026-12-30. Code read at origin/dev `ba0a6e849`; the forges' docs and the probes, 2026-12-30.

## 1. Problem

A merge, a push or a finished check is seen at the merge queue's next pass, up to 5 minutes later
(`mergeQueueEvery`, `internal/dispatchsvc/mergequeuechore.go`). The CI loop, the conflict hand-off and
close-on-merge read that pass, so they wait too. Wanted: about one minute, on GitHub, GitLab, Bitbucket
(cloud and self-hosted) and with no forge, with no open port, no public address and no secret of ours.

## 2. Design

A small watch beside the pass asks one question, "did something change?". When the answer is yes, the
existing pass runs now. It decides nothing, and reads no request that the pass does not read itself.

**It watches what the pass reads, so it needs no GitLab or Bitbucket reader.** `deriveRun` reads
(`mergequeuechore.go`):

| The pass reads | When | The watch asks |
|---|---|---|
| origin's branches and tips (`:436`), or the local ones | always | git: §4 |
| pull requests and checks, through `gh` (`:450`) | GitHub with `gh` on PATH | also `gh`: §3 |

Without `gh` the CI loop is off (`ci.on = false`, `:463`). A pass started by a GitLab pipeline
would read nothing new. The day a forge gets a CI reader, its probe comes with it, behind the same interface:

    probe(ctx) (answer, wait, err)   // answer: compared with the last one, never read; wait: how long the forge asks

## 3. GitHub with `gh`, beside §4

1. **Requests.** `gh api -i` on `repos/{owner}/{repo}/pulls?state=all&sort=updated&direction=desc&per_page=10`,
   with `If-None-Match` and the last ETag as received, quotes and `W/` included. It covers opened,
   closed, merged and a draft made ready. `gh api` talks to github.com unless told otherwise (`gh help api`), so a GitHub
   Enterprise host is given with `--hostname`, from origin.
2. **Checks.** `repos/{owner}/{repo}/commits/{head}/check-runs?per_page=100` the same way, only while `ci.loop` is
   on, one after the other, 10 heads at most a round, in turn. The heads are the open requests of the last pass whose
   checks still run, those with no check yet whose head was first seen less than 10 minutes ago (a check takes a moment to
   register), and the base's tip while its own checks run (the CI loop waits on them). Commit statuses, the older API,
   wait for the 5-minute pass.
3. **Read the status line, not the exit code:** a 304 makes `gh` exit 1.

## 4. Every project, with git

- **A remote:** `git ls-remote --heads origin`, the pass's own command (`RemoteTips`, `mergequeue/git.go:19`),
  with its environment (`mergeQueueEnv`: nothing may prompt). The answer is the whole list. A push, a new or
  deleted branch and a merge each change it: a merge moves the base.
- **No remote, or a remote that is a path:** the local branches (`LocalTips`, `mergequeue/git.go:29`). Nothing
  leaves the machine.
- **No git repository:** no watch. The pass itself says so today and reads nothing (`:399`).

**Not seen without `gh`, and why that is right:** a request opened, closed or approved on the forge with no push, and a
pipeline. The pass does not read them there either.

## 5. What each project gets

| Project | Watch | Seen in about a minute | Credentials | Limit, against 80 rounds an hour |
|---|---|---|---|---|
| GitHub, `gh` | §3 and §4 | opened, push, merge, close, checks | `gh`'s own, and the person's git | a 304 is free with authorization [1]; probed: the used count did not move |
| GitHub Enterprise Server, `delivery.forge = github` | §3 with `--hostname`, and §4 | the same | the same | the server's; not probed |
| GitHub, no `gh` | §4 | push, merge | the person's git | none published for git that we found |
| GitLab.com | §4 | push, merge | the person's git | SSH: 600 a minute per user, project and command [2]; HTTPS also counts in the plan's 5,000 an hour (Free) |
| GitLab self-managed | §4 | push, merge | the person's git | SSH: 600 a minute by default [3]; the administrator may change it |
| Bitbucket Cloud | §4 | push, merge | the person's git | 60,000 git operations an hour [4] |
| Bitbucket Data Center | §4 | push, merge | the person's git | HTTP: when the administrator turns it on, 60 at once then 5 a second [5]; SSH apart |
| Another host (`none`) | §4 | push, merge | the person's git | the host's |
| No remote (`local`) | §4 | commit, merge | none | none |

**Why not their APIs now.** GitLab answers 304 to its ETag, but the request still counts (probed:
`ratelimit-remaining` 499, then 498), and `glab` would be needed. Bitbucket answers 304 too; its docs do not say
whether that is free, authenticated calls start at 1,000 an hour [4], and we found no Bitbucket command in
Atlassian's own CLI reference [6]: we would hold a secret. Neither would tell the pass anything it reads.

## 6. Rules

1. **In the dispatcher, only while it holds its lease,** asked before each round (`HoldsDispatch`, as
   `mergeQueuePass` does). Its own goroutine, 10 s at most per command: no wake waits for it.
2. **It writes nothing on the bus.** It starts the pass inside the process, beside the delivery's mark
   (`Due`, `dispatch/mergequeuechore.go:57`), which is not touched. The pass keeps its fenced write.
3. **An answer is covered only by a pass that began after it was read and ended with no `Reason`.** An answer that
   differs from the last covered one makes a pass due, and it stays due until then. So a first answer makes a pass due
   too: after a start, `off` then on, a changed probe (`gh` installed, `delivery.forge` or origin changed), a new head.
   That is one pass more after a start and one per pushed head, and nothing between a pass and the first answer is lost.
   `pass` returns nil when it could not read (its record says why), so it tells the watch in the process.
4. **At most one pass a minute because of the watch.** What is due waits for that minute. After a pass that could not
   read, the wait doubles, up to 5 minutes. A delivery's mark still runs a pass at once.
5. **The 5-minute pass stays.** It covers what the watch misses.
6. **An error is "unknown",** for that request alone: no pass, the last covered answer kept, so a change during an outage is seen after it. An
   answer cut short, empty where there were branches, or with no status line is an error.
7. **After an error, wait** what the forge asks (`retry-after`, `x-ratelimit-reset`, `x-poll-interval`), else
   double the interval up to 5 minutes: a broken login is then tried as often as today. The first good answer
   gives the interval back.
8. **Health says it once,** as text on the merge queue's check, when a request of the watch has had no good answer for
   5 minutes. The check reads the pass's record, so the watch hands its words to the next pass, which writes them
   there as it does the CI loop's (`rec.CI`). Text only, never Warn or Fail: Warn there is a For you item.
9. **One setting, `forge.watch_every`:** 45 s by default, 30 s at least, `off` for no request at all. Read at each
   round. In `config/keys.go`, the machine's or a project's.

**How long, then:** up to 45 s for the probe, 5 s for the loop (`Poll`), and the pass (20 s at most). About half a minute
in the middle, a little over a minute at worst; more when a pass has just run (rule 4).

### How the Go side is done

Asked by the person: git alone, done as well as Go allows (§8). The standard library is enough.

- **One goroutine asks, one decides.** The watch's goroutine runs the probes one after the other and sends each answer on
  a channel. The merge queue's loop, which runs the passes, reads it in its `select` and alone holds rule 3's state (last
  covered answer, what is due). So there is no lock, and two passes never overlap.
- **No overlap between rounds.** A `time.Timer` is set again when a round has ended, never a ticker. A round has 30 s
  in all, 10 s per command, both by context; the heads it had no time for are first in the next round.
- **A command that hangs leaves nothing behind.** `git` starts a helper (`git-remote-https` or `ssh`), and a context's end
  kills only the process Go started. So `run` (`mergequeue/forge.go:97`) puts the command in its own process group and its
  `Cancel` kills the group, as `internal/caprun/caprun.go:132` starts its own; its `WaitDelay` of 1 s stays. The pass gains it too.
- **Backoff** doubles from the interval to 5 minutes (rule 7), plus up to a tenth at random, never less than the forge
  asked. The first round after a start waits a random part of the interval: several projects on one machine do not ask together.
- **The cheapest question.** With git's protocol 2, its default, the server sends the branches only; without it, every request's
  ref too. Probed on a public repository of 320 branches and 6,253 refs: 51 KB of trace against 780 KB. The person's own
  `protocol.version` is left as it is. On GitHub, a 304 has no body.
- **Tests of the loop** use `testing/synctest`: its clock is false, so an hour of backoff runs at once. The acceptance tests of §7
  keep real processes.

**No Go git library.** `go-git` v5.19.5 was read and tried on the same public repository:

| | the person's `git` | `go-git` |
|---|---|---|
| Login over https | their credential helpers | none is read: no code for it in the library. We would have to fetch and hold the secret |
| Login over ssh | their whole ssh config, any key | ssh-agent only, unless we pass a key; of the ssh config it reads the host name and the port |
| What the server sends | the branches (protocol 2) | all 6,253 refs: its own table marks protocol 2 as not supported [7] |
| One question | 0.5 s | 0.7 s |
| Dependencies | none | 19 modules in the probe, 8 MB for that program alone |

It would save starting one process every 45 s, and break the access of a person whose git works today.

**Not in this work:** webhooks; review or request comments sent to agents; any change to what a pass decides;
`cmd/busmon`; a CI reader for GitLab or Bitbucket.

## 7. Acceptance tests

Written on their own branch, before the coder starts, when the build's turn comes (§8). Fake `gh` and
`git` on PATH, no network, a short interval through the test's configuration.

| Case | Holds |
|---|---|
| 304 with exit 1; the same list of branches | no pass |
| a new ETag; a branch pushed, deleted; the base moved | one pass each, on §3 or §4 as the project is |
| a check that finishes; one still running; `ci.loop` off | one pass; none; no request for checks |
| the start pass reads, then a merge, then the first answer; the same after `off` then on, and after a changed probe | one pass, and the merge is in it |
| a check that finishes between the pass and its head's first answer | one pass |
| a head with no check yet, whose checks then register and finish; the base's checks finish | a pass each time |
| on GitHub: a push to a branch with no request; a push to the base with no request open | one pass each |
| a pass that cannot read, then one that can | it stays due; the waits double; one good pass, then none |
| ten changes in a minute; a change 10 s after a pass | one pass more, and the last change is in it |
| 429 with `retry-after`; no `gh` login; a timeout; an answer cut short, or empty | it waits as rule 7 says, the 5-minute pass runs, health says it once, as text, and nothing is added to For you |
| a change during an outage | one pass at the first good answer |
| the lease lost; `off`; no git repository | no command at all |
| a real repository with no remote: a commit, then a merge | one pass each |
| a remote that asks for a password | no prompt, an error |
| a git whose helper hangs | after the timeout neither is still running; the next round comes |

**Measure, before and after,** on GitHub and on a repository read through git: ten merges, from the merge to the pass that
saw it, median and worst; and the requests counted in an idle hour. Done when the median is under 60 s and GitHub's
idle hour costs no more than today.

## 8. Answers of the person

Their reply of 2026-12-30, `1798649358130-0`: "1A, 2A, 3A", to the three questions of `1798649313037-0`. Question 1 there
is the push lock's; 2 and 3 are these.

1. **GitLab and Bitbucket get pushes and merges within about a minute, through git (§4).** Their CI results stay unread,
   as today. Set aside: a CI reader for GitLab through `glab`.
2. **It is built after the native broker's five PRs.**

Asked again by master, they confirmed both: git alone, "but optimised with the best Go has" (`1798663052531-0`, see "How the Go
side is done" in §6), and after the broker (`1798663149201-0`).

## 9. Sources

1. <https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api>
2. <https://docs.gitlab.com/user/gitlab_com/rate_limits/>
3. <https://docs.gitlab.com/administration/settings/rate_limits_on_git_ssh_operations/>
4. <https://support.atlassian.com/bitbucket-cloud/docs/api-request-limits/>
5. <https://confluence.atlassian.com/spaces/BitbucketServer/pages/976171954/Improving+instance+stability+with+rate+limiting>
6. <https://developer.atlassian.com/cloud/acli/reference/commands/>: seen through a search on 2026-12-30, not proof that none exists.
7. <https://github.com/go-git/go-git/blob/main/COMPATIBILITY.md>

**Probes, 2026-12-30.** GitHub, this repository, gh 2.108.0: 200, then 304 with exit 1, `x-ratelimit-used` 9 both times.
GitLab.com, `gitlab-org/cli`, no login: merge requests and pipelines each 200, then 304, one request counted each time.
Bitbucket Cloud, `tutorials/markdowndemo`, no login: pull requests 200, then 304, no rate header.
`git ls-remote --heads`: GitHub 0.4 s (317 branches), GitLab 0.6 s (610), Bitbucket 0.5 s, this repository over its own
origin 1.7 s (108). Self-hosted servers were not probed.
