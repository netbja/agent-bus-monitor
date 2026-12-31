# Retro: push-lock-build (2026-12-31)

Applied by docs on branch `retro/push-lock-build`, from `agentbus retro show push-lock-build`, whose output follows unchanged. The one row was accepted (entry `1798706224991-0`) and is applied with its trailers.

```text
retro push-lock-build · routed · owner coder · ask 1798705918416-0
Root cause: the lock predicts what git will do, and I wrote git's rules from memory. I took any get-url error for git failing, where exit 2 only means the repository does not configure that remote; and I took helper names for letters and digits, where git also takes - + . and the empty name. My tests held the cases I had thought of, so they agreed with the mistake.
1. accepted (1798706224991-0) · context · CLAUDE.md · 0df3c59eda6facf481469ff4cd108ce0add9e76f
   lesson: A rule about what another program accepts or answers comes from its source or a run of it, not from memory
   change: add one rule of three lines before "An invariant gets a test per path into it"
   evidence: 1798667033220-0, 1798668945114-0
   scope project; class: to the person (a protected file (CLAUDE.md); weakens or names a check: "test"; protected word: "allow"; protected word: "push")
   digest: a638e365fcfb3fa3ffd76616c75f00b53830680c7ef91b6149db55965bf6e341
   | diff --git a/CLAUDE.md b/CLAUDE.md
   | --- a/CLAUDE.md
   | +++ b/CLAUDE.md
   | @@ -114,4 +114,7 @@
   |    (r3-pr9: three rejects, one cause), at the press and again when it acts. Send Esc and the key in one
   |    write too: the terminal joins them into Alt+key, which must be a no (ui-merge-y).
   | +- **Code that predicts another program takes its rule from that program.** What git, tmux or a client
   | +  accepts, refuses or prints is read in its source or run, never recalled: name the source beside the
   | +  rule, and test the edges it allows and a real failure of it (push-lock-build: two rejects, one cause).
   |  - **An invariant gets a test per path into it.** Several branches reach one rule: test each
   |    (board-redesign-1: one path tested, the other's mutant survived).
```
