- **A project on the native broker can be taken whole** (native-broker step 5, first part; still no project there). The broker gives a copy
  of a project's file while others write, puts one in its place (the former stays 14 days as `<project>.db.replaced`,
  and comes back by itself if the broker is killed in between; a file that would not open is refused first), makes, deletes and lists
  projects, and tells who watches which ones changed. No command does it yet: `agentbus backup` and `restore` come next. At its opening, a file more than half free, by
  more than 16 MiB, is made smaller. `agentbus broker status` shows each project's size; the hourly health check
  `native-files` fails for a file that is damaged or does not open and warns past 256 MiB. Never copy a `.db` file by hand while the broker runs: its last
  writes may be in the `-wal` beside it.
