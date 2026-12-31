# Retro: chat-simple-acc (2027-01-01)

Applied by docs on branch `retro/chat-simple-acc`, from `agentbus retro show chat-simple-acc`, whose output follows unchanged. The one row was accepted (entry `1798758557753-0`) and is applied with its trailers.

```text
retro chat-simple-acc · routed · owner architect · ask 1798749416426-0
Root cause: three rejects of new acceptance tests (evidence) came when a wrong build passed them (trigger): one check typed a letter that itself moved the keyboard back, and a forged entry lacked the end of the real text (mechanism), because both were written from memory of the design and not from what the code does with a key or writes in an entry (cause).
1. accepted (1798758557753-0) · skill · roles/architect.md · 52812501fbf8bf745aa28a6d9da7b03570adfd9d
   lesson: A check that repairs the state it checks, or a forged text that is not the real one, lets a wrong build pass
   change: add two sentences after the rule on wrong builds, in Acceptance tests before code; no conflict, that rule asks for a wrong build and does not say why one is missed
   evidence: 1798741626350-0, 1798744221422-0
   scope general; class: to the person (weakens or names a check: "test"; weakens or names a check: "check"; protected word: "typed")
   digest: 4676684689728bf89de7b296469c8703901292fc67b2525e373f6a348e91c637
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -56,6 +56,8 @@ wrong goes back to the architect, who fixes it on a branch of its own. A small t
   |  straight to a coder without a spec, needs no acceptance tests.
   |  Before their first challenge, list each sentence of the spec they cover beside one wrong build that breaks it
   |  alone, and run that build: its test must fail. A sentence with no such build is named in the challenge as not tested.
   | +A check between two steps of a test must not itself put right what it checks: a key typed to see where the
   | +keyboard is may move it there. A text that a test forges is copied whole from the code that writes it, cited by file and line.
   |  A test that accepts more than one result (a tolerance, a range, a share of the output) states why each is right at that
   |  exact input, and one of its wrong builds is off by the smallest step in the middle only, with both ends right.
   |  
```
