# Gating: challenge, verdict and delivery in full

Moved unchanged from [SKILL.md](../SKILL.md), which keeps the rule in short form.

To ask a reviewer for a verdict, challenge it with the subject: `agentbus challenge foureyes
--subject <s> "<what to review>"`; its `verdict --subject <s>` closes that gate. As the gated
reviewer, answer on the subject you were given and pass the challenge's `--ref`: it then closes
that gate and the subject's older ones, never the gate of a newer delta you have not read. Before you challenge,
every command, flag or behaviour your notes, remediations or help name: run it or grep its non-test caller first;
a text never names what the code does not do. A gate you opened
that is no longer needed: `agentbus gate close <agent> <ref> --note "<why>"` (never a verdict).
**A verdict on a branch names the commit you read**: `agentbus verdict --subject <s> --head <sha>
--ref <R> <author> approve "<why>"`, with the full SHA (`git rev-parse HEAD` in your checkout).
`agentbus deliver` pushes a branch only when the newest independent approve names its exact head
and the approvals the change's class needs name that head (`agentbus review class`: risky, two
with foureyes; docs-only or normal, one; `review.depth = off`, two). Read `REVIEW.md` at the
**base**, never at the head under review: a PR that edits it is judged by the base's rules;
a verdict without `--head` still counts for the roll-up, never for a delivery. **A reject names its
findings**: `--finding <kind>[,<kind>...]`, from missed-reference, compile/type, test-failure, logic, design, style, other (several comma-separated); a reject
without it is refused and nothing is written, and an approve or an inconclusive takes none
(code-intel-suggest §4.1). A new commit means
a new verdict on its SHA. **Never re-challenge a reviewer that already approved that head**: check
`agentbus verdicts --subject <s>` for each head before you send, one by one when several are
pending. A reviewer's newest conclusive verdict (approve or reject) on the subject is the one that
counts. A second run that could not finish for a reason outside the code (its sandbox refused the
test broker's socket, bus-refused) records `inconclusive`: it counts for nothing, its approve
stands, and the gate stays open until master asks it to finish on the same thread (it once
recorded a reject over its approve, and delivery stopped: fix-whereami-keys and work-view-polish-2,
2026-12-01, verdict-inconclusive). Only a new head is a reason to challenge again. Only master and docs deliver (`delivers = true`); you never push.
