- **A stale background count clears when the process tree shows none.** A hooks task that runs as a
  process of the client (a shell, a command monitor) is believed only while the dispatcher's process
  source, read, sees a descendant at work: the Stop list of a resumed session can keep tasks whose
  process is gone (master's `background task ×3`, busmon's `bg3`, 2026-12-15). The stall guard, the
  drain and busmon's `bgN` now leave them out; a subagent or a workflow, which runs in the client, is
  still counted; a tree not read changes nothing. The observation carries it as `bg_procs_read`.
