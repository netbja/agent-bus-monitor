# Governance: what the review rules cost and what they catch (2026-12)

- **Scope:** whether this project's review rules pay for themselves. The rules are two reviewers
  bound to the exact head (4-eyes), a merge queue, a CI loop, conflict hand-offs, and an audit trail.
  This is a read-only first pass: no code was changed, nothing new is stored, and there is no dollar
  figure.
- **Read:**
  - the verdict ledger (`agentbus verdicts --json`, 4,640 verdicts);
  - the audit trail (`agentbus audit export --since 90d`, 1,011 entries);
  - the history archive (`agentbus history`);
  - the request board (`agentbus request --json`) and `agentbus merge-queue --json`;
  - `agentbus tokens` (by day, by agent, `--unattributed`);
  - merged PRs from `gh` (number, head SHA, creation and merge times, first commit's author date);
  - `git log origin/dev`.

  Everything was read on 2026-12-05 at about 15:20 UTC, on `origin/dev` at `116b42a6`.
- **Author:** architect, 2026-12-05, for the person's brief (thread `1796483834057-0`, confirmed
  by their typed go `1796483928031-0`), task `governance-measure-1`.

## Verdict

**The critique still stands, with one number that answers part of it.** Nothing here shows that two
reviewers deliver fewer defects than one agent with one review, because there is no single-review
arm to compare with (section 5). What the data does show:

- **The second reviewer changes the work, often.** In 19 days, 452 PRs were merged into `dev`: 451
  deliveries, as #681 and #682 merged one head twice (section 1).
  - On 178 of them (39%), a reviewer rejected a head that foureyes or reviewer-codex had approved,
    and the author then pushed a new head before the merge.
  - Those are 253 reject verdicts, each counted once: reviewer-codex 184 (on 124 PRs), foureyes 67
    (on 67 PRs), security 2.
  - A single-review arm keeps one of foureyes and reviewer-codex. If it kept the one that approved,
    none of those 253 rejects would have been written.
  - **Whether they were defects or noise is not measured**: that needs the 253 reject messages
    graded, the first follow-up in section 4.
- **The cost is rounds and hours, not blocked work.**
  - Median: 2 review rounds per PR, and 1.9 hours from the first commit to the merge.
  - 66% of PRs needed more than one round.
  - Reviewers wrote 36% of the output tokens on the one day that can be split by agent.
- **It does not catch everything.** Four defects reached `dev` despite two approvals. Each was a
  test broken by two PRs that crossed, or by one PR that left a golden file stale. Each was fixed
  by a follow-up PR within the day.
- **Three of the rules caught nothing in this window, for reasons of their own:**
  - **The CI loop:** no CI runs on PRs (the repository has no `.github/workflows`).
  - **The merge queue's stale-approval block (#920):** it keeps no record of what it blocked.
  - **The audit trail:** it covers 5.3 days, not 90 (section 3).

**What would turn this into an answer:** grade the 253 single-reviewer rejects (a few hours of
reading, no code), and run the baseline arm, which is the person's decision (section 5).

## 1. Volume

| What | Number | Evidence |
|---|---|---|
| PRs merged into `dev` (the dev flow started 2026-11-16) | **452**, from 2026-11-16 17:27 to 2026-12-05 15:13 UTC | `gh pr list --state merged --search "merged:>=2026-10-20"`, kept where `baseRefName = dev` |
| …of which code (`coder/`, `coder2/`, `feat/`, `fix/`, `refactor/`, `perf/`, `test/`, `chore/`) | 327 | branch prefix |
| …specs (`spec/`, `architect/`) | 73 | branch prefix |
| …docs, retros and memory (`pr/`, `retro/`, `docs/`, `memory/`) | 52 | branch prefix |
| PRs whose final head carries at least one verdict | **452 of 452** | the join in section 6: the merged PR's `headRefOid` equals a verdict's `head` |
| PRs merged since 2026-10-20, all bases | 898. On 707, the final head carries a verdict; the 191 others are older PRs, mostly into `main`, from before verdicts recorded a head (1,592 ledger verdicts have none) | same query |
| #681 and #682: one head merged twice | Both PRs have the same final head (`71fac6f6`, release notes), merged 22 s apart under one subject. The ledger cannot tell them apart, so every per-PR figure below counts them once, as #682: **451 deliveries** | `gh` (`headRefOid`); section 6, step 4 |
| Verdicts on those 451 deliveries, each counted once (section 6, step 4) | 2,093: foureyes on 451, reviewer-codex on 432, security on 37 | verdict ledger |
| PRs reviewed by one reviewer only | 19: #557 to #605, foureyes alone, the first two days of the dev flow | verdict ledger (section 6, step 4) |
| Steps per PR | **not measured**: a request names a delivered PR on 51 of 609 records only (`delivered.pr`), so steps cannot be counted per PR (section 4) | `agentbus request --json` |

## 2. What the governance caught

### 2.1 Rejects that led to a change before the merge

A reject on head H counts when the same subject later received a verdict on a different head, and
the PR merged at that later head. This is the brief's definition ("a reject that led to a change
before merge").

| Reviewer | Rejects followed by a new head | …foureyes or reviewer-codex (the other one) approved H: a single-review miss | …the other one rejected H too | …no verdict from the other one on H |
|---|---|---|---|---|
| reviewer-codex | 348 | **184** (on 124 PRs) | 114 | 50 |
| foureyes | 222 | **67** (on 67 PRs) | 105 | 50 |
| security | 6 | **2** (#1012, #959) | 4 | 0 |
| **All** | **576, on 268 PRs** | **253, on 178 PRs** | 223 | 100 |

- **Counted once:** each reject is one verdict id, counted for one PR (section 6, step 4).
- **Only the two functional reviewers count as "the other approved".** A single-review arm keeps
  foureyes or reviewer-codex, never security, so a security approve on H is not counted
  (foureyes, `dncwpavb9l49`). If security's approves are counted too, the column reads 266 on 179
  PRs (reviewer-codex 190, foureyes 74, security 2).

- **Evidence:** every reject is a ledger id. Samples:
  - reviewer-codex: `1796480232794-0` (#1031), `1796480011428-0` (#1030), `1796470764770-0`
    (#1029);
  - foureyes: `1796468900194-0` (#1028), `1796468909592-0` (#1027), `1796442496763-0` (#1023);
  - security: `1796370170766-0` (#1012), `1796167774228-0` (#959).

  Section 7 lists every single-reviewer reject by id.
- **Rejects that did not change the head:** 45 rejects fell on the head that merged, all by
  reviewer-codex, on 34 PRs.
  - **44 were withdrawn before the merge:** reviewer-codex approved the same head later.
  - **1 was overruled:** `1794953373568-0` on #593.
  - **1 came after the merge:** `1794870641462-0` on #571. That PR merged on foureyes' approval
    alone, during the two single-review days (section 1). The reject was right: its point
    (`identity.as = anonymous`) was fixed by #580, whose title says "reviewer-codex on #571". It
    is the one defect in this window that a single review let through and a second review caught,
    late.
- **What this does not say:** that a reject found a defect. A reject may be about a test, a name,
  a document, or a point the reviewer got wrong. 44 withdrawals in 19 days show that some are.
  Grading them is section 4's first item.

### 2.2 CI loop hand-offs

**0.** The archive holds no "CI failed on PR #" directive (`agentbus history --grep "CI failed on"
--limit 0`).

- `ci.loop` is `true` (`agentbus config get ci.loop`).
- But the repository defines no workflow (`.github/workflows` is absent), and the only GitHub runs
  are on `main` (`gh run list`). The loop has had no failing check to hand back.
- So this is not a measurement of the loop. Whether to add CI on PRs is the person's decision.

### 2.3 Conflicts returned to their owner

**7 hand-offs on 6 PRs**, all merged afterwards:

| PR | Owner | Hand-off id |
|---|---|---|
| #956 | coder | `1796251841640-0` |
| #969 | coder2 | `1796279447377-0` |
| #974 | coder2 | `1796279447401-0` |
| #988 | coder2 | `1796331281042-0` |
| #992 | coder | `1796333559621-0` |
| #1018 | coder | `1796433311303-0`, then `1796463381280-0` |

None reached the escalation ("still conflicts with", 0 found). Source: `agentbus history --since
2026-11-16 --grep "Rebase it onto"`, the owner copy, not master's "For your information" copy.

### 2.4 Stale or rewritten approvals the merge queue blocked (#920)

**Not measurable.** The queue derives its rows on each pass and overwrites its cache. No audit
action and no stream entry records a blocked row. Today's snapshot (`agentbus merge-queue --json`)
holds no blocked row. Section 4 says what it would take.

### 2.5 Defects that reached `dev` despite two approvals

**4 found**, each a test that went red on `dev`, each fixed by a follow-up PR:

| Broken by | What broke | Fixed by | Evidence |
|---|---|---|---|
| #765 and #769, crossed | `TestEveryKeySaysWhenItApplies` (`dispatch.auto_compact`) | #775 (`04c1755f`) | coder2's report `1795606319366-0`; #775's title |
| #797 | the audit and wip goldens without the pause banner | #805 (`69d88940`) | master's directive `1795645853207-0` |
| #875 and #880, crossed | the report-links goldens | #885 (`3f1ba3be`) | #885's title |
| #982 | the Settings goldens (two new defaults) | #991 (`92e3e88f`) | history `1796331638573-0`; #991's title |

- **One more, with one approval:** #571 merged on foureyes alone. reviewer-codex's later reject
  was fixed by #580 (section 2.1).
- **Searched:**
  - `git log origin/dev -i --grep '^revert'`: no revert in the window;
  - commit subjects that cite another PR together with a fix word;
  - `agentbus history --grep "dev red"` and `--grep "DEV IS RED"`.
- **Not found by this method:** a defect that broke no test and whose fix does not cite its cause.
  Section 4 lists it.

## 3. What it costs

### 3.1 Review rounds

A round is a distinct head that received a verdict under the PR's subjects, up to the merge.

| Class | PRs | Rounds: median / p75 / p90 / max | More than one round | Rejects per PR: median / p90 / max |
|---|---|---|---|---|
| code | 327 | 2 / 3 / 4 / 7 | 213 (65%) | 1 / 3 / 8 |
| spec | 73 | 3 / 4 / 6 / 11 | 60 (82%) | 2 / 5 / 12 |
| docs, retro, memory | 51 | 2 / 2 / 3 / 14 | 26 (51%) | 1 / 2 / 5 |
| **all** | **451** | **2 / 3 / 4 / 14** (mean 2.33) | **299 (66%)** | **1 / 4 / 12** (662 in all) |

- **A subject can span several PRs:** 24 PRs share one of 13 subjects with another PR merged into
  `dev`. Each verdict is counted for one PR only (section 6, step 4), so no verdict, round or reject
  is counted twice.
- **Most rounds:**
  - #645 (`busmon-merge-idea`): 14 rounds, 5 rejects;
  - #833 (`code-intel-spec`): 11 rounds, 12 rejects;
  - #688 (`broker-hardening`): 11 rounds, 10 rejects.

### 3.2 Hours to merge

| Class | First commit to merge: median / p75 / p90 / max | PR opened to merge: median / p90 |
|---|---|---|
| code | 2.4 / 6.1 / 12.7 / 64.7 h | 0.8 / 9.2 h |
| spec | 1.1 / 3.0 / 9.5 / 20.5 h | 0.7 / 8.3 h |
| docs, retro, memory | 0.4 / 2.2 / 6.1 / 33.1 h | 0.2 / 5.3 h |
| **all** | **1.9 / 5.5 / 12.3 / 64.7 h** | **0.6 / 8.7 h** |

- **"First commit"** is the author date of the PR's first commit (GraphQL `commits(first:1)`). A
  rebase keeps it.
- **The hours include:** the wait for the merge itself (by master or the person), quota pauses, and
  nights.
- **They do not separate** authoring time from review time. Section 4 says why.

### 3.3 Tokens

The per-agent split exists for today only, and the daily totals for the last 8 days only
(`agentbus tokens --days` stops at 8). So **tokens per PR over the window cannot be read**. What
can:

| Window | Input, uncached and cache write | Cache read | Output | PRs merged into `dev` | Per merged PR |
|---|---|---|---|---|---|
| 2026-11-28 to 2026-12-05 (8 days, attributed) | 67.6 M | 7,279 M | 15.3 M | 181 | 374 k input, 40.2 M cache read, 84.5 k output |

Today (2026-12-05, partial day), by agent. The agents' sum equals the day's total, Codex included:

| Who | Input (uncached + write) | Output | Share of output |
|---|---|---|---|
| Reviewers: reviewer-codex, foureyes, security | 3.77 M | 631 k | **36%** |
| Authors: coder, coder2, architect, docs | 3.27 M | 1,055 k | 60% |
| master, sentinel | 2.15 M | 79 k | 4% |

- **Not attributed** (`agentbus tokens --unattributed`, today): OpenAI 3.19 M input and 358 k
  output, 196 M cache read; Anthropic 85 k write and 7 k output.
  - No project's session record names them. They may be the person's own Codex sessions, another
    project's, or an unproven reviewer session.
  - They are not folded into either row above.
  - The OpenAI part is larger than reviewer-codex's attributed share, so the reviewers' 36% may be
    understated or overstated.
- **One day is not the window.** A day of specs weighs differently from a day of code.

## 4. What could not be measured, and what it would take

| Number | Why not | What it would take |
|---|---|---|
| Whether a reject found a defect | A reject's severity is in its text, not in a field | **No code.** Grade the 253 single-reviewer rejects (or a random 60) as defect, test gap, wording or wrong, from their ids (section 7). The most useful next step |
| Tokens per PR, and per reviewer per PR, over the window | `tokens` keeps 8 days by day and today by agent; no token count names a subject or a request | A per-request token stamp: the dispatcher adds the session's counters to the request it is working on. New persistence, the person's decision |
| Steps per PR | `delivered.pr` is on 51 of 609 requests | Fill `delivered.pr` at every merge, from the merge queue's own join (head SHA) |
| Stale approvals blocked (#920) | The queue overwrites its rows and records no block | An audit action `blocked-stale` (head, PR, reason) on the queue's pass |
| CI catches | No CI on PRs | A workflow running `go test ./...` on PRs: the person's decision. The loop then has input |
| Defects that broke no test | No link from a fix to its cause | A `Fixes-merged: #N` trailer on follow-up PRs, or the graded rejects above |
| Authoring time against review time | The first verdict is visible, but not when an agent started or stopped writing | `request accept` and the challenge times exist per request, but they are joined to PRs only through `delivered.pr` (row 3) |
| The audit trail over 90 days | It starts on 2026-11-30 07:12 UTC: v0.35.0, which added it (#792), was installed that day. It covers 5.3 days | Time. It keeps 90 days, so in March it covers this window |
| Anything before 2026-10-20 | The verdict ledger starts then; heads are recorded from about 2026-11-14 | Not recoverable |

## 5. The baseline arm: one coder, one reviewer (not run)

The brief leaves it to the person. Here is what it would take.

- **The task:** one small, self-contained idea that is already open. The proposal is the Braille
  graphs in busmon's Tokens screen (`docs/memory/open-questions/2026-11-17-braille-graphs.md`). It
  touches one busmon screen, has goldens, and has no protocol or security path.
- **The arm:**
  - one coder;
  - one reviewer, foureyes, which is the person's choice to make;
  - the subject delivered with `delivery.single_approval` set for it only;
  - no second reviewer, no security.
- **What it records:** rounds, hours (first commit to merge), and tokens per agent per day, read
  each evening with `agentbus tokens --by agent` (the per-agent split lasts one day).
- **What it gives:**
  - the cost side of the single-review arm, on one task;
  - not a defect rate. One task cannot give one, and the same task done twice is not wanted.
- **The honest limit:** with one task, the comparison is an anecdote. The graded rejects of
  section 4 are the larger sample, and they cost no code.

This task stops here. It is the person's decision.

## 6. Method and how to reproduce

Every number above comes from these reads, joined in Python over the saved JSON:

1. **Merged PRs:**
   `gh pr list --state merged --limit 1500 --search "merged:>=2026-10-20" --json
   number,headRefOid,mergedAt,createdAt,baseRefName,headRefName,title`.
2. **First commits:** GraphQL `repository.pullRequests(baseRefName:"dev", states:MERGED)
   { number commits(first:1) { totalCount nodes { commit { authoredDate } } } }`, paged by 100.
3. **Verdicts:** `agentbus verdicts --json` (all 4,640; the ledger is capped at 10,000).
4. **Join:**
   - A PR's subjects are those of the verdicts whose `head` starts with the PR's `headRefOid[:8]`.
   - **Each verdict is counted for one PR only.** A verdict on a PR's own final head belongs to
     that PR, if it comes no later than its merge plus 60 s. Any other verdict of the subject
     belongs to the first PR of that subject merged at or after the verdict (plus 60 s). Result:
     2,093 verdicts, 2,093 distinct ids.
   - **The tie: two PRs with the same final head.** Only #681 and #682 (`71fac6f6`). A verdict
     names a subject and a head, never a PR, so nothing in the ledger separates them. They are
     counted as one delivery, under #682, the later merge (a fixed choice; the ledger offers no
     better one). The pair's 3 verdicts are counted once. #681 is left out of
     every per-PR figure (reviewer-codex, r2 reject `dncwv2peb04k`).
   - This matters for the 24 PRs that share a subject. r1 of this report gave a shared subject's
     verdicts to every sibling and counted some rejects twice (reviewer-codex's reject
     `dncwpavpsh9u`).
   - A PR's rounds are the distinct heads of its verdicts.
5. **Rejects followed by a new head:** a reject whose head differs from the merged head.
6. **"The other reviewer approved H":** another reviewer's approve on the same subject and the same
   head.
7. **Hand-offs:** `agentbus history --since 2026-11-16 --grep "Rebase it onto" --json`, and `--grep
   "CI failed on"`.
8. **Defects on `dev`:** section 2.5's searches.
9. **Tokens:** `agentbus tokens --project agent-bus-monitor --days 8 --by day --json`, `--by agent
   --json`, and `--unattributed --json` (run under `agentbus run --cap --mem 1G --time 3m`).

**What a rerun will not match exactly:**

- Each verdict's id time decides whether it falls before a merge.
- The history archive keeps what it archived. The live `cmd` stream rolls in about a day.
- Today's token split changes until midnight.

## 7. Appendix: the 253 single-reviewer rejects, by reviewer and PR

Each is a reject on a head that the other functional reviewer (foureyes or reviewer-codex)
approved, followed by a new head before the merge (section 2.1). 253 ids, each listed once,
under the one PR it is counted for (section 6, step 4). Read one with `agentbus verdicts
--subject <s>` or `agentbus history --thread <id>`.

**reviewer-codex** (184 rejects, 124 PRs):

#1031 `1796480232794-0`; #1030 `1796480011428-0`; #1029 `1796470764770-0`; #1025 `1796465090258-0`; #1018 `1796424180993-0`; #1017 `1796423454826-0`; #1015 `1796419712526-0`; #1010 `1796367039092-0`; #1006 `1796367402332-0`; #1001 `1796340557204-0`; #999 `1796337106593-0`, `1796337418608-0`, `1796338160607-0`; #996 `1796335363419-0`; #995 `1796335384020-0`, `1796335508198-0`; #994 `1796333702229-0`; #989 `1796292308527-0`; #987 `1796304003422-0`; #984 `1796284512319-0`; #982 `1796285680804-0`; #980 `1796278862522-0`, `1796282102429-0`; #975 `1796276648541-0`, `1796276675325-0`; #973 `1796273608494-0`; #972 `1796179667481-0`, `1796180282845-0`; #968 `1796259564901-0`; #967 `1796255917070-0`; #965 `1796255916638-0`, `1796256522744-0`, `1796257467400-0`; #959 `1796149488539-0`, `1796153555503-0`, `1796155444511-0`, `1796178070275-0`; #958 `1796251762010-0`; #957 `1796159904892-0`, `1796166499066-0`, `1796177775727-0`; #954 `1796248374850-0`; #953 `1796248799817-0`; #950 `1796164307978-0`; #948 `1796162657575-0`; #947 `1796161006695-0`, `1796161023974-0`; #945 `1796147650197-0`, `1796153563111-0`, `1796155454236-0`, `1796156913023-0`; #943 `1796159164200-0`, `1796160047778-0`; #939 `1796145771648-0`, `1796146069755-0`, `1796147650135-0`; #937 `1796150224084-0`; #935 `1796147051630-0`, `1796147762966-0`, `1796147917611-0`; #934 `1796134851085-0`, `1796142694205-0`; #930 `1796131890040-0`, `1796131905816-0`; #926 `1796026343982-0`, `1796131458394-0`, `1796132020120-0`; #925 `1796023077761-0`, `1796023217420-0`; #920 `1796023483285-0`; #909 `1795986247669-0`; #905 `1795981728489-0`; #902 `1795978118965-0`; #901 `1795977417831-0`; #900 `1795977551788-0`; #896 `1795969385112-0`, `1795969399133-0`; #895 `1795963043779-0`, `1795963820627-0`, `1795964432277-0`; #892 `1795956037569-0`, `1795957475180-0`; #890 `1795950846831-0`; #888 `1795945630669-0`, `1795948087959-0`, `1795949097058-0`; #881 `1795940265432-0`; #880 `1795908631177-0`; #879 `1795909425259-0`, `1795910419008-0`; #869 `1795887041852-0`; #867 `1795883254751-0`; #862 `1795869260379-0`; #858 `1795859167644-0`, `1795860132955-0`; #856 `1795859015382-0`; #853 `1795856220178-0`; #844 `1795817643604-0`; #843 `1795816187840-0`; #840 `1795808821222-0`; #837 `1795739951156-0`; #836 `1795739781876-0`; #833 `1795734551631-0`, `1795734901422-0`, `1795735135387-0`, `1795737102359-0`, `1795737434605-0`; #832 `1795737404936-0`; #831 `1795736857667-0`; #829 `1795726441625-0`; #825 `1795675666808-0`; #816 `1795655134027-0`; #814 `1795655733238-0`; #806 `1795632283824-0`; #804 `1795638151611-0`; #797 `1795630771652-0`; #789 `1795609916623-0`; #782 `1795610045083-0`, `1795610162738-0`; #781 `1795610044834-0`; #780 `1795609917446-0`; #779 `1795609916488-0`; #773 `1795592088032-0`; #771 `1795575397463-0`; #769 `1795574033604-0`; #768 `1795574033497-0`; #765 `1795555960565-0`, `1795555971149-0`; #758 `1795362562257-0`; #752 `1795340737784-0`; #746 `1795300406643-0`; #743 `1795287764052-0`; #733 `1795286046146-0`; #732 `1795286144479-0`; #730 `1795283761903-0`; #721 `1795262851847-0`; #718 `1795261195114-0`; #715 `1795257365672-0`, `1795259225024-0`; #705 `1795252716815-0`; #702 `1795251920765-0`; #701 `1795250548794-0`; #696 `1795248630094-0`; #694 `1795248433067-0`, `1795248448586-0`; #690 `1795228141340-0`, `1795228934176-0`, `1795229068679-0`; #687 `1795223004911-0`; #677 `1795218046153-0`; #673 `1795206870828-0`, `1795207134020-0`, `1795207152601-0`; #663 `1795192492404-0`; #657 `1795188647741-0`, `1795189085445-0`; #652 `1795182156612-0`; #646 `1795172832957-0`, `1795173180403-0`, `1795173380455-0`, `1795173606036-0`, `1795173873353-0`; #645 `1795170210996-0`; #643 `1795167691369-0`; #640 `1795132563512-0`; #638 `1795124088405-0`; #631 `1795066440266-0`, `1795066814411-0`, `1795067019173-0`, `1795067196497-0`; #622 `1795049265647-0`, `1795049362139-0`; #611 `1794964242146-0`; #610 `1794961645412-0`; #601 `1794956080498-0`; #598 `1794955836415-0`; #595 `1794952780655-0`; #581 `1794872375706-0`, `1794872561293-0`, `1794872954509-0`, `1794873188722-0`; #576 `1794866617124-0`; #548 `1794810743835-0`, `1794810762176-0`

**foureyes** (67 rejects, 67 PRs):

#1028 `1796468900194-0`; #1027 `1796468909592-0`; #1022 `1796436317287-0`; #1017 `1796424350118-0`; #998 `1796336886576-0`; #993 `1796332900389-0`; #989 `1796292186344-0`; #987 `1796304643911-0`; #984 `1796274052508-0`; #934 `1796134563735-0`; #904 `1795981271754-0`; #903 `1795981897139-0`; #897 `1795970120076-0`; #894 `1795960989979-0`; #883 `1795941801555-0`; #876 `1795903905211-0`; #860 `1795867698218-0`; #859 `1795860815439-0`; #850 `1795853373644-0`; #849 `1795853198159-0`; #847 `1795819187443-0`; #843 `1795815514292-0`; #841 `1795813589477-0`; #832 `1795737000843-0`; #827 `1795732396276-0`; #811 `1795649393865-0`; #806 `1795634963468-0`; #792 `1795610812302-0`; #772 `1795575792900-0`; #771 `1795575456537-0`; #770 `1795575010073-0`; #768 `1795574372600-0`; #762 `1795557250656-0`; #753 `1795342177544-0`; #748 `1795301883354-0`; #747 `1795294534996-0`; #746 `1795288387760-0`; #743 `1795288783576-0`; #737 `1795289373994-0`; #729 `1795283274674-0`; #728 `1795283041861-0`; #724 `1795279696788-0`; #723 `1795278671610-0`; #719 `1795262273142-0`; #714 `1795255785880-0`; #698 `1795252495261-0`; #697 `1795251385068-0`; #689 `1795225578051-0`; #667 `1795194999846-0`; #665 `1795193706055-0`; #660 `1795189340767-0`; #659 `1795189903295-0`; #658 `1795188907062-0`; #655 `1795187953708-0`; #654 `1795183717034-0`; #652 `1795181694547-0`; #651 `1795179532211-0`; #650 `1795177602587-0`; #649 `1795176369717-0`; #643 `1795167062305-0`; #636 `1795071968116-0`; #621 `1795047665134-0`; #609 `1794959722691-0`; #592 `1794952720187-0`; #583 `1794879971155-0`; #575 `1794865935073-0`; #549 `1794811150409-0`

**security** (2 rejects, 2 PRs):

#1012 `1796370170766-0`; #959 `1796167774228-0`
