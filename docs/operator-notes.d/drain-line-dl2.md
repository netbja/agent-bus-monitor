- **busmon draws the update of the agents on one row** (drain-line step dl2), in the place of the "still on old build"
  alert: how many have moved, who moves now, whom it waits for. It replaces the rows per agent. Alerts that are less
  urgent are counted on it; a more urgent one (a pause, the broker) keeps its own row above.
  - **Amber (`!`) only when you can act:** you are in the agent's terminal, a line is typed there and not sent, your yes
    is needed, or an earlier update left an agent stopped. Amber comes from the `kind` in `drain.ndjson`, never from its text.
  - **Green for 8 s** when nothing is left on the old version, grey for 8 s when some stay. After a full end, the alert
    comes back only if the dispatcher has looked since.
  - **Red (`✗`) stays** until the next update starts, busmon restarted or not: an update that failed, one that was killed
    in a move, or an agent that an earlier one left with no terminal. An update killed while it only waited leaves no row.
  - **The record counts only between two looks at `drain.lock` that agree**; else busmon keeps what it drew and reads
    again 500 ms later. `starting…` is a drain that holds the lock and has not written its own record yet.
  - A click on the row does what `/drain` does. Its window, and the key that clears a red row, come with step dl3.
