# Retro: ux-refonte-mockups (2026-12-27)

Applied by docs on branch `retro/ux-refonte-mockups`, from `agentbus retro show ux-refonte-mockups`, whose output follows unchanged. The one row was accepted (entry `1798358314099-0`) and is applied with its trailers.

```text
retro ux-refonte-mockups · routed · owner architect · ask 1798357132655-0
Root cause: in the first mock-up Enter opened a question, sent its preselected answer and then confirmed a merge (1798325305516-0), because the key walk tried pairs of keys for errors and never repeated one key to see what it sends.
1. accepted (1798358314099-0) · skill · roles/architect.md · dfdf1b994f26302292dcb1c32cf1731b8782a1f6
   lesson: A repeated key must never confirm
   change: add one sentence after the rule on new keys; no conflict found
   evidence: 1798325305516-0, 1798325299217-0
   scope general; class: no rule matched (routing to the peers comes later: you decide)
   digest: bddcc232a9e71703b195b90f8d3f183c265c7e26041fea6a35466ba5fb4a1a2d
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -66,2 +66,3 @@ A safety guarantee ("X never happens") names the condition it depends on (a term
   |  A new key names keys.go's existing bindings for it (global, the panel, an input that is active) and the key test that covers it.
   | +A key that sends an answer or confirms an act differs from the key that opens it: repeat the opening key twelve times from the start, and nothing is sent.
   |  A fact taken from a reviewer's verdict or from a line number (the list a rule sits in, a count) is re-read at its owner before the spec repeats it; a state read in one project recommends nothing for another project or for a machine-wide file.
```
