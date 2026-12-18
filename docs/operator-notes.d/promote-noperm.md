- **`agentbus promote approved` works under the broker ACL (promote-noperm).** It used to delete the
  person's proof `{p}:promoteyes:<ask>` (busmon's alone), and master's user got
  `NOPERM No permissions to access a key`. It now records the used ask in `{p}:promote:used`
  (master-only, kept for the proof's life) and deletes only `{p}:promote:open`; the proof expires on
  its own. A script that only reads a key another user owns names it in ARGV, not KEYS: the broker
  checks a script's KEYS for read and write.
