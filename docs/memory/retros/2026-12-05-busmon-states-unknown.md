# Retro: busmon-states-unknown (2026-12-05)

Applied by docs on branch `retro/busmon-states-unknown`, from `agentbus retro show busmon-states-unknown`, whose output follows unchanged. Both rows were accepted by the person's typed yes and are applied, one commit each with their trailers.

```text
retro busmon-states-unknown · routed · owner coder2 · ask 1796430066666-0
Root cause: both r1 rejects (1796426980649-0 foureyes, 1796427721154-0 reviewer-codex) are one fault. The new Plan-board line was decided from planState's read flags, but busmon's screen draws s.planState, takeSnapshot's partial copy, which keeps no read flags. My tests and mutants called planBoard on the poller's st.plan, so all passed while the running app never showed the line; both reviewers saw it by running busmon.
1. accepted (1796433156272-0) · skill · roles/coder.md · 43d12f05516e585ee22ab960890a97369a47cd4a
   lesson: A busmon view's test asserts what the screen draws: through takeSnapshot (a partial copy of shared) and the view, never on the poller's state, and the change is run in busmon once before its challenge.
   change: In the paragraph "When master dispatches a task", after "it never assigns the state the action should produce.", add: "A busmon view's test goes through takeSnapshot and the view (the screen draws that partial copy of shared, never the poller's state), and the change is run in busmon on a disposable broker once before its challenge." Extends the user-action rule; no conflicting rule in the file.
   evidence: 1796426980649-0, 1796427721154-0
2. accepted (1796433172743-0) · skill · roles/coder2.md · c1beaf0c20faaf0d1409bed01b8907ecc81579cb
   lesson: Same lesson for the second implementer, whose role file lacks the user-action rule.
   change: In the paragraph "When master dispatches a task: implement it test-first", after its first sentence, add: "A test of a user action drives it and asserts what it produced; a busmon view's test goes through takeSnapshot and the view (the screen draws that partial copy of shared, never the poller's state), and the change is run in busmon on a disposable broker once before its challenge." No conflicting rule in the file.
   evidence: 1796426980649-0, 1796427721154-0
```
