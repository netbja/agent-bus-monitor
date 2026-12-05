- **A verdict's author must be the challenger of the challenge its `--ref` names.** `agentbus
  verdict --ref <id> <author> …` refuses, writing nothing, when `<id>` is open on the reviewer
  and was opened by another agent (the message names the challenger to use); master's and the
  conductor's challenges may name any author, and no ref, or a ref no longer open, is not
  checked. A wrong author used to put the verdict in the wrong agent's ledger, retros and
  wake (reviewer-codex's acl-sync-1 verdicts named coder for coder2's challenge).
