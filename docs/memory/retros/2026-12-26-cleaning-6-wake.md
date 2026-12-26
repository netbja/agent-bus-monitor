# Retro: cleaning-6-wake (2026-12-26)

Applied by docs on branch `retro/cleaning-6-wake`, from `agentbus retro show cleaning-6-wake`, whose output follows unchanged. The one row was accepted (entry `1798271217990-0`) and is applied with its trailers.

```text
retro cleaning-6-wake · routed · owner coder · ask 1798234744635-0
Root cause: five of the six rejects follow one chain: the hold on an agent whose relaunch was not proved was first missing on the next pass, then derived from a capped log, then ended by an event of another terminal, because I fixed each reported case without first writing what sets the hold, where it lives and what alone ends it.
1. accepted (1798271217990-0) · skill · roles/coder.md · f55b545fb7ef99dfefb5e9989e57f837144e0a11
   lesson: A state that holds an unsafe action back lives with what it protects, and only evidence of the same instance, after it began, ends it
   change: add four lines at the end of "The tests a task gets"; no conflict with a rule there
   evidence: 1798219259707-0, 1798224062825-0, 1798224906052-0, 1798228566259-0, 1798229781953-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: 527a87d516f8b2fbab5f3e079021dd202ccc22519b30a5f6ee1f1e07e45ff790
   | diff --git a/roles/coder.md b/roles/coder.md
   | --- a/roles/coder.md
   | +++ b/roles/coder.md
   | @@ -51,6 +51,10 @@ and one test for each existing command or option the change touches, showing it
   |  before. Nothing padded beyond that. When no meaningful test is possible, say why in the PR and run
   |  functional checks instead. A spec step you cannot run yourself (a live check on the person's
   |  clients) goes to master before your first challenge, to be scheduled or split into its own step.
   | +A state that holds an unsafe action back is stored with what it protects, for as long,
   | +never read from a capped log. Before the code, list what alone ends it: evidence
   | +that names the same instance, after the hold began. Test the pass after the failure, the
   | +log rolled over, and another instance's event.
   |  
   |  **Your base.** `<base>` below is the project's delivery base: `agentbus config --project <p>` shows
   |  it as `delivery base` (the template's `[delivery] base`, else the machine's `delivery.base`, `main`
```
