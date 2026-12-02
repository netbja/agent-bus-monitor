- **The concierge's broker side (concierge step 1a):** a new ACL user `concierge` (created by
  `./setup.sh acl on` with the others) reads every project and writes only the host project
  `concierge`'s own keys, never another project's `cmd`, board or lease; a process under the
  registered concierge (its ancestry) logs in as it, never one that only sets
  `AGENT_BUS_AGENT=concierge`. An install with ACL on gets that user's password at the
  next `./setup.sh acl off` then `on`; until then `rotate-redis-password` refuses, naming its missing
  password file, and nothing can log in as `concierge` (no concierge runs before step 2). Three new kinds, `{concierge}:person` (the person's typed
  lines), `:rejected` and `:person:pinned`, are busmon's alone (`aclPersonOnly`): no agent, master,
  service or the concierge writes them. Four settings, read from step 2 on:
  `concierge.context_recent` (30), `concierge.context_read_max` (20), `concierge.person_maxlen`
  (2000), `concierge.person_max_age` (30 days).
