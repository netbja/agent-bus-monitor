- **The history archive is read only beside its own broker.** The archive on disk
  (`$XDG_STATE_HOME/agentbus/<project>/history`) is keyed by the project's name, not by broker, so a
  `--test-broker` once read the real archive. The archiver now keeps a random id in the archive's
  `cursor.json` and the dispatcher writes it, fenced, to `{p}:archive-id` (dispatcher-only, runtime) on
  every pass. `agentbus history`, `show` and `economy` read the archive only when the broker it connects to holds the same
  id, and otherwise says why on stderr (`archive not read: …: live streams only`). With the broker down,
  history now reads nothing, not "archive only": no broker can say the archive is its own. After an
  upgrade, the archive is read again once the restarted dispatcher's first pass has named it (a minute).
