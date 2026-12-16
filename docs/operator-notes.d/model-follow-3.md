- **A follow profile's launch now keeps its trail on the bus (model-follow §4, §6, §7, step 3).**
  `roles launch` reads the profile's two records: `{p}:modelyes:<profile>` (the person's yes to a new
  generation or codename, made over today's floor; only busmon and admin may write it under the ACL users,
  and busmon's dialog that writes it comes with step 4) and `{p}:modelfollow:<profile>` (the id it last
  followed). A launch that followed records the id; one that followed, held a proposal, ran stale, fell back
  or was refused writes a `model-follow` audit line (actor the role, target the profile; History's Audit
  list), the entry's outcome `refused` only when the launch is. A dry run writes nothing. A bus it cannot
  reach, or records it cannot read, are said on stderr and the launch decides from the floor; a failed
  write never stops a launch. A floor changed by a PR leaves both records ignored. `roles doctor` and
  `swap --back` read the same records.
