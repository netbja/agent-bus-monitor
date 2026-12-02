- **The retros' rejected list is master's at the broker (security on retro-yes-parser):** it moved
  from `rej|` fields of `{p}:retros`, which every agent could write, to `{p}:retros:rejected`, a
  master-only kind. With `broker.acl` on, an agent's write or delete there is refused (NOPERM):
  only master's `retro route` and `retro unreject` write it. Propose still refuses a repeat by
  reading it. The `rej|` fields an earlier release left are still read until master's next route or
  unreject moves them, once: only a field naming a routed retro's row recorded rejected, with that
  row's file and lesson, is moved; any other (one an agent wrote) is dropped, and from then on no
  `rej|` field is read. The users.acl rules change: run `./setup.sh acl off` then
  `on` so the broker gets them. Until then `retro route` writes a rejection to the old field, so
  the loop keeps working without the new protection, and `retro unreject` is refused, naming that
  remedy. Also fixed: a retro record changed between read and write now retries, as it was meant
  to.
