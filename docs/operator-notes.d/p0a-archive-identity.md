- **A project's history archive belongs to its id, not to its name** (project-lifecycle P0a). A project created again
  under a deleted one's name showed the deleted one's conversations (SEC-01). Each project now has a random id on its
  broker, `{p}:project-id`, which the dispatch service claims once and nothing replaces; it goes when the project's
  keys are deleted. The archive is `$XDG_STATE_HOME/agentbus/<project>/history/<id>/`, and every reader (busmon's chat
  and History page, `agentbus history`, `show`, `thread`, `economy`, `mem person`, the approval checks) opens it through
  that id alone. With the broker down no archive is read, since nothing says which one is the project's.
  - **After the upgrade:** the restarted dispatcher copies the project's archive into its new directory at its first
    pass, seconds for 256 MB. Until then the readers show the live streams and say `this project's archive is not ready
    yet: agentbus health history says why`; an approval or a retro whose reply is no longer in the stream says the same and waits. A project whose dispatcher you do not start again stays there.
  - **The broker's rules need `acl sync`** when `broker.acl` is on: the dispatcher may not write the new key before.
    `agentbus update` runs it; after an install from a checkout, run it yourself from busmon's row, or with
    `agentbus acl check`, then `agentbus acl sync --all --expect <digest>`. Until then nothing is archived, the streams keep their
    entries (`cmd` about a day), and the archive resumes with no gap once it has run.
  - **What is copied:** the entries the broker proves are this project's: those not older than the oldest entry any of
    its streams still holds. Older ones stay behind, and `agentbus history` and the History page count them: `<n> older entries
    kept under this name are not proved to be this project's: set apart in <path>`. An archive that two brokers fed is
    not copied at all; an entry that says other than the broker's entry of the same id shows one.
  - **The old files stay on the disk.** `history/*.jsonl`, copied or not, is never read, changed or pruned any more,
    `history.keep_days` included, and it holds conversations. Delete those files by hand if you do not want them; a later step will
    do it.
  - **`history.keep_days = 0`** still archives nothing, but the project gets its id, and its older archive stays readable.
  - **A new health check, `history`,** warns at the first failed attempt with the reason, and fails after an hour.
  - Going back to an older build brings the defect back, and that build does not see the archive in `history/<id>/`.
