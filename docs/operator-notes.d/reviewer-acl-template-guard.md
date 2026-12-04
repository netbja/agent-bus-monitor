- **`./setup.sh acl on` needs every active project's template on the broker's host.** It makes the
  reviewer users only for the projects with a template there (`~/.config/agentbus/projects/<p>.toml`);
  a project active on the broker (any key of its own, as `busmon --list` finds it) with none would have
  them left out on a first `on`, revoked with their password files on a rerun. With `broker.reviewers`
  set, `acl on` (dry run too) refuses that and names the projects, changing nothing: put the template
  there, `busmon --delete <p>` a retired project, or pass `--without-project <p>` to go on without its
  reviewer users. An unreadable broker refuses too. `rotate-redis-password` with `broker.acl` on refuses
  while a live `rev:` user would keep its old password (its project without a template here: the same
  three ways; one no longer made: run `acl on` first). A new project needs `acl on` again on that host;
  the rotation and `update` regenerate nothing.
