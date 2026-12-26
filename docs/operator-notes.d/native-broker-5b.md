- **`agentbus backup` and `restore` take a project of the native broker** (native-broker step 5, second part; still no project there). The archive
  holds its whole file, `native/<project>.db`, beside the Redis projects' lines. Such an archive is of format 2, which an older agentbus
  refuses. `restore --force` replaces the file, also a damaged one, and the former stays 14 days as `<project>.db.replaced`. A restore never
  moves a project from one broker to the other: it is refused when the project is on the other one here. The broker must be running
  (`agentbus broker start`). A native project nobody can copy is left out of the archive, which the others still have, and the run fails and
  names it; its earlier archive is kept. Until the audit trail is converted, a `--force` on a native project warns that its audit line is not written.
