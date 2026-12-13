- **With broker.acl on, master's `agentbus deliver` may mark the merge queue due** (`{p}:mergequeue:due`):
  master's broker user now writes that key, as the dispatcher's does; an agent's user still may not. Before,
  the delivery succeeded but printed "marking the merge queue due failed: NOPERM", and the PR reached For
  you only at the next 5-minute pass. docs delivers as the agent user, so its deliveries still print that
  line (harmless) until the docs user question (ACL question e) is decided.
