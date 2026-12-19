- **Guardrail paths (claude-bp item 2).** `.agentbus/guardrails`, read from the base only, lists the
  paths whose change can weaken the project's own checks; `.agentbus/**`, `.claude/**`,
  `scripts/check.sh` and `REVIEW.md` are always on it (a floor the file cannot remove), and
  `agentbus doctor setup` proposes the file with the defaults and the Verify block's manifests. The
  dispatcher's merge-queue pass classifies each approved head's changed paths (`git diff-tree
  --no-renames`, in its isolated repository) against it: a row that changes one reads `guardrail
  change`, and a row it could not classify (a read failed, or a dispatcher older than this change:
  restart the services after the update) reads `paths not classified: treated as guardrail`. On such
  a row busmon's merge dialog lists the paths and takes the word `guardrail`, not `yes`, and writes
  the person's `{p}:guardyes:*` proof beside the merge yes; `agentbus merge approved` refuses the
  row without it, and `deliver` never calls a guardrail change small. The merge row also reads
  amber `check.sh never ran on this head` when `scripts/check.sh` is on the base and the forge lists
  no check (still mergeable). A gated Claude Code role (`check_gate`) launches with Edit denies on
  the guardrail paths (its folder and `.worktrees/*`), Read denies on ignored secret files and an
  Edit deny on the role manifest, built at launch and never committed; a shell still writes them:
  the barrier is the merge, and against a direct push the forge protection `doctor setup` prints.
