# Retro: foryou-needs-master (2026-12-03)

Applied by docs on branch `retro/foryou-needs-master`, from `agentbus retro show foryou-needs-master`, whose output follows unchanged. Row 1 was accepted by the person's typed yes and is applied, in its own commit with its trailers.

```text
retro foryou-needs-master · routed · owner coder · ask 1796255785637-0
Root cause: reviewer-codex's r2 finding (1796166499066-0, repeated at r3 as 1796177775727-0) passed my tests because TestTriageNeedsReadReportOnly set f.unread.read[id] by hand instead of opening the report: the state the bug never produced was assigned, so markRead's early return went untested. r1's finding (1796159904892-0) came from the running app, the case the tests never drove.
1. accepted (1796255828522-0) · skill · roles/coder.md · 2447ca028e3ab383ab1b2b97d1c750c3f5551362
   lesson: A test of a user action drives that action (the keys, the real call) and asserts what it produced; it never assigns the state the action should produce, which hides a path that never sets it.
   change: In the paragraph "When master dispatches a task: implement it test-first", after its first sentence, add: "A test of a user action drives it (the keys, the real call) and asserts what it produced; it never assigns the state the action should produce." No conflicting rule in the file.
   evidence: 1796166499066-0, 1796177775727-0
```
