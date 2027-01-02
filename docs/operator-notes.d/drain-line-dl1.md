- **A holder drain writes who takes part and why each waits** (drain-line step dl1), for busmon's one row to come. In
  the project's state directory, beside `drain.lock`:
  - **`drain.ndjson`** begins with the run's pid, then names each agent on an old build before the first look. A wait, an
    agent left and the end have a `kind`; an agent that left the old build by another way is `gone`. Busmon of an older
    build drops what it does not know.
  - **`drain.now`** (0600) is what runs under the agents whose background work is waited for, as of the last look. It is
    removed at the end; one that a killed drain left goes when the next one starts.
  - **An agent that ended while the drain restarted the dispatcher is named by the next drains too**, with the command
    that brings it back, until it runs again: `<agent>: stopped by an earlier drain: run …`.
  - Both files are any agent's to write: they decide nothing but what is drawn. What a yes passes is read from the
    terminal and its two flags alone, as before.
