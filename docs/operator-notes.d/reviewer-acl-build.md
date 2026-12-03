- **Reviewer broker users (`broker.reviewers`, the person's, empty until the relay ships).** With
  `broker.acl` on, a role it names (by its process tree, or by its name with no agent above it) logs in as `rev:<project>:<role>`: it reads its project only (no
  `SCAN`/`KEYS`/`RANDOMKEY`) and writes only its outbox, its inbox's group and its receiver/armed keys; a
  process whose ancestry cannot be read gets `rev:<project>:-`, which writes nothing. Each password
  lives alone at `$XDG_STATE_HOME/agentbus/reviewer-auth/<project>/<role>/redis.env` (else
  `~/.local/state/...`), 0600 in 0700, refused if open, foreign or a link; never in
  `~/.config/agentbus`. `./setup.sh acl on` writes them for every project with a template (run it
  again after adding or removing a project or a reviewer: it adds the missing users live, keeps the
  existing passwords, and deletes a reviewer user no longer made, with its file); `rotate-redis-password` rotates the ones with a file. Master, the concierge,
  observers and delivering roles are dropped from the list: they get no reviewer user, and
  `agentbus config` says so (`acl on` reads `ROLES_TOML`, else the checkout's `roles.toml`, and refuses
  when it cannot).
