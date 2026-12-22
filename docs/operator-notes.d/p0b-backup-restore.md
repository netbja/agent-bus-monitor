- **A backup and a restore follow the project's id** (project-lifecycle P0b). A backup took all of a project's
  `history/`, a deleted project's conversations of the same name included, and a restore wrote into that shared folder.
  A backup now takes `history/<id>/` alone, the id read at the same instant as the project's keys, and a restore writes
  there alone. `{p}:project-id` is a record, so a restored project is the same project, its history readable at once.
  - **A project with no id yet has its history left out of new backups:** `left out: state/<project>/history (nothing says
    yet which project of this name wrote it…)`, with `--secrets` and in the daily run too. That is every project whose
    dispatcher has not run since the upgrade, a suspended one included. The files stay on the disk; start its dispatcher
    once (`agentbus resume` or `up`), and before that keep a backup made before the upgrade: `backup.keep` counts the new ones.
  - **A backup from before the ids** may hold two projects' history. A restore of its keys and files together draws the
    project an id and copies what the restored streams prove, by the rules of the P0a note: `history: <n> entries copied to
    <path>`, and how many stay in the backup alone. `--files-only`, and a project with no key in the backup, leave the
    history out and say so. The copy holds the dispatch lease for its few seconds; it fails, counted refused, when a
    dispatcher has it, and the keys and the other files are restored all the same.
  - **What is on this host already is not touched:** files kept in `history/` by an older build, or another id's, are neither
    read nor changed by a restore. A backup whose `project-id` is malformed restores nothing of that project.
  - An older build restores a new backup's files to the same place, but does not read them there.
