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
and both reviewers approved that head;
a verdict without `--head` still counts for the roll-up, never for a delivery. A new commit means
a new verdict on its SHA. Only master and docs deliver (`delivers = true`); you never push.
