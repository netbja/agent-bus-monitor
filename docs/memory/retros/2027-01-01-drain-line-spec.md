# Retro: drain-line-spec (2027-01-01)

Applied by docs on branch `retro/drain-line-spec`, from `agentbus retro show drain-line-spec`, whose output follows unchanged. The one row was accepted (entry `1798842371706-0`) and is applied with its trailers.

```text
retro drain-line-spec · routed · owner architect · ask 1798842341592-0
Root cause: the spec told the person which command gives the way back after a failed drain, without listing the states that show this text nor reading what the command prints in each. Five of its seven rejects each found one more state where it prints nothing.
1. accepted (1798842371706-0) · skill · roles/architect.md · afe9a9c3c5f8a04360e0cbf51ec6cc056787325d
   lesson: A text that promises the result of a command is wrong in each state where the command gives nothing, and review finds those one at a time.
   change: a text that tells a person what to do next carries a table of the states that show it and what the command does in each, with a test for each row
   evidence: 1798814089091-0, 1798820152088-0, 1798822052893-0, 1798822063260-0, 1798822897974-0
   scope general; class: to the person (weakens or names a check: "test")
   digest: a61df8c6f360804d3a31b1ee24061c290ae4718683f2ab5e1f8605d6afb46040
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -71,2 +71,3 @@
   |  A safety guarantee ("X never happens") names the condition it depends on (a terminal feature, a timing, a platform), lists each input it does not cover with a test for it, and calls a timing heuristic best effort.
   | +A text that tells a person what to do next ("run X: it prints Y") has a table before its challenge: each state that shows the text, and what X does in that state, read in X's body, with a test for each row. Where X gives nothing, the text does not promise it.
   |  A new key names keys.go's existing bindings for it (global, the panel, an input that is active) and the key test that covers it.
```
