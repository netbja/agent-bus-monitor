# The forge watch: a change on the forge is seen within about a minute

Status: draft r1, not built. Two questions open (§8). Asked by master `1798634070668-0`, from the person's
directive of 2026-12-30. Code read at origin/dev `ba0a6e849`; the forges' docs and the probes, 2026-12-30.

## 1. Problem

A merge, a push or a finished check is seen at the merge queue's next pass, up to 5 minutes later
(`mergeQueueEvery`, `internal/dispatchsvc/mergequeuechore.go`). The CI loop, the conflict hand-off and
close-on-merge read that pass, so they wait too. Wanted: about one minute, on GitHub, GitLab, Bitbucket
(cloud and self-hosted) and with no forge, with no open port, no public address and no secret of ours.

## 2. Design

A small watch beside the pass asks one question, "did something change?". When the answer is yes, the
existing pass runs now. It decides nothing, and reads no request that the pass does not read itself.

**It watches what the pass reads, so it needs no GitLab or Bitbucket reader.** The pass has two branches
(`deriveRun`, `mergequeuechore.go:450` and `:463`):

| The pass reads | When | The watch asks |
|---|---|---|
| pull requests and checks, through `gh` | GitHub with `gh` on PATH | `gh`: §3 |
| branches and their tips, through git | everything else: GitHub without `gh`, GitLab, Bitbucket, another host, no remote | git: §4 |

On the second line the CI loop is off (`ci.on = false`, same place). A pass started by a GitLab pipeline
would read nothing new. The day a forge gets a CI reader, its probe comes with it, behind the same interface:

    probe(ctx) (answer, wait, err)   // answer: compared with the last one, never read; wait: how long the forge asks

## 3. GitHub, with `gh`

1. **Requests.** `gh api -i` on `repos/{owner}/{repo}/pulls?state=all&sort=updated&direction=desc&per_page=10`,
   with `If-None-Match` and the last ETag as received, quotes and `W/` included. It covers opened, pushed,
   closed and merged. `gh api` talks to github.com unless told otherwise (`gh help api`), so a GitHub
   Enterprise host is given with `--hostname`, from origin.
2. **Checks.** For each open request of the last pass whose checks still run,
   `repos/{owner}/{repo}/commits/{head}/check-runs?per_page=100` the same way: only while `ci.loop` is on, one
   after the other, 10 heads at most a round. Commit statuses, the older API, wait for the 5-minute pass.
3. **Read the status line, not the exit code:** a 304 makes `gh` exit 1.

## 4. Everything else, with git

- **A remote:** `git ls-remote --heads origin`, the pass's own command (`RemoteTips`, `mergequeue/git.go:19`),
  with its environment (`mergeQueueEnv`: nothing may prompt). The answer is the whole list. A push, a new or
  deleted branch and a merge each change it: a merge moves the base.
- **No remote, or a remote that is a path:** the local branches (`LocalTips`, `mergequeue/git.go:29`). Nothing
  leaves the machine.
- **No git repository:** no watch. The pass itself says so today and reads nothing (`:399`).

**Not seen, and why that is right:** a request opened, closed or approved on the forge with no push, and a
pipeline. The pass does not read them there either.

## 5. What each project gets

| Project | Watch | Seen in about a minute | Credentials | Limit, against 80 rounds an hour |
|---|---|---|---|---|
| GitHub, `gh` | §3 | opened, push, merge, close, checks | `gh`'s own | a 304 is free with authorization [1]; probed: the used count did not move |
| GitHub Enterprise Server, `delivery.forge = github` | §3, `--hostname` | the same | `gh`'s own | the server's; not probed |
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
3. **At most one pass a minute because of the watch.** A change seen sooner waits for that minute; it is never
   dropped. A delivery's mark still runs a pass at once.
4. **The first answer after a start is only kept:** the first pass runs anyway. So is the first after the
   probe changes (`gh` installed, `delivery.forge` or origin changed).
5. **The 5-minute pass stays.** It covers what the watch misses.
6. **An error is "unknown":** no pass, the last good answer kept, so a change during an outage is seen after it. An
   answer cut short, empty where there were branches, or with no status line is an error.
7. **After an error, wait** what the forge asks (`retry-after`, `x-ratelimit-reset`, `x-poll-interval`), else
   double the interval up to 5 minutes: a broken login is then tried as often as today. The first good answer
   gives the interval back.
8. **Health says it once,** on the merge queue's check, when the watch has had no good answer for 5 minutes, and
   says it no more once it has one. Never a fail: it wakes nobody.
9. **One setting, `forge.watch_every`:** 45 s by default, 30 s at least, `off` for no request at all. Read at each
   round. In `config/keys.go`, the machine's or a project's.

**How long, then:** up to 45 s for the probe, 5 s for the loop (`Poll`), and the pass (20 s at most). About half a minute
in the middle, a little over a minute at worst; more when a pass has just run (rule 3).

**Not in this work:** webhooks; review or request comments sent to agents; any change to what a pass decides;
`cmd/busmon`; a CI reader for GitLab or Bitbucket.

## 7. Acceptance tests

Written on their own branch, before the coder starts, when the person gives the build its place (§8). Fake `gh` and
`git` on PATH, no network, a short interval through the test's configuration.

| Case | Holds |
|---|---|
| 304 with exit 1; the same list of branches | no pass |
| a new ETag; a branch pushed, deleted; the base moved | one pass each, on §3 or §4 as the project is |
| a check that finishes; one still running; `ci.loop` off | one pass; none; no request for checks |
| the first answer; the first after the probe changes | kept, no pass |
| ten changes in a minute; a change 10 s after a pass | one pass more, and the last change is in it |
| 429 with `retry-after`; no `gh` login; a timeout; an answer cut short, or empty | it waits as rule 7 says, the 5-minute pass runs, health says it once |
| a change during an outage | one pass at the first good answer |
| the lease lost; `off`; no git repository | no command at all |
| a real repository with no remote: a commit, then a merge | one pass each |
| a remote that asks for a password | no prompt, an error |

**Measure, before and after,** on GitHub and on a repository read through git: ten merges, from the merge to the pass that
saw it, median and worst; and the requests counted in an idle hour. Done when the median is under 60 s and GitHub's
idle hour costs no more than today.

## 8. Questions for the person

1. **What GitLab and Bitbucket projects get now.**
   - **A (recommended):** pushes and merges within a minute, through git, as in §4. No tool to install, no secret.
     Their CI results stay unread, as today.
   - B: also a CI reader for GitLab through `glab`: a second piece of work, in the pass first, then the watch.
     Bitbucket would need a token of ours, so it stays with A.
2. **When it is built.**
   - **A (recommended):** after the native broker's five PRs, as the directive says.
   - B: before them.

## 9. Sources

1. <https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api>
2. <https://docs.gitlab.com/user/gitlab_com/rate_limits/>
3. <https://docs.gitlab.com/administration/settings/rate_limits_on_git_ssh_operations/>
4. <https://support.atlassian.com/bitbucket-cloud/docs/api-request-limits/>
5. <https://confluence.atlassian.com/spaces/BitbucketServer/pages/976171954/Improving+instance+stability+with+rate+limiting>
6. <https://developer.atlassian.com/cloud/acli/reference/commands/>: seen through a search on 2026-12-30, not proof that none exists.

**Probes, 2026-12-30.** GitHub, this repository, gh 2.108.0: 200, then 304 with exit 1, `x-ratelimit-used` 9 both times.
GitLab.com, `gitlab-org/cli`, no login: merge requests and pipelines each 200, then 304, one request counted each time.
Bitbucket Cloud, `tutorials/markdowndemo`, no login: pull requests 200, then 304, no rate header.
`git ls-remote --heads`: GitHub 0.4 s (317 branches), GitLab 0.6 s (610), Bitbucket 0.5 s, this repository over its own
origin 1.7 s (108). Self-hosted servers were not probed.
