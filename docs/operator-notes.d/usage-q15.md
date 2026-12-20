- **The tokens pass also writes `{p}:tokens:q15`** (usage overview PR1): the counts of `{p}:tokens` per
  15-minute bucket, the last 24 hours by Redis `TIME` (`_meta.from` is the first bucket), replaced whole
  each pass. A bucket with no field is a measured zero only while `_meta.partial` is false; while a
  restarted dispatcher is still rescanning, every bucket is a gap. busmon's U page reads it for the open
  project only (the 24h chart); the agents' ACL user cannot write it.
