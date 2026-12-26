- **busmon's `/drain` moves the agents left on an older holder build** (dev-review step D3); a click on the "holder
  draining" notice opens it too. It names each agent, its build and the target one, and on the yes runs
  `agentbus holder drain <project>` in a session of its own: closing busmon does not stop it. What a shell would show
  is in `drain.log`, in the project's state directory.
  - **The target build is the installed `agentbus`'s**, read from the new `agentbus build` line of `agentbus version`:
    a busmon left open over an update is itself an older build.
  - **It asks nothing when it cannot know:** a holder that gives no answer, a build it cannot read, a drain already
    running, a terminal too small to show every agent. It says which. With no holder on this machine it shows the
    command to run where the agents run.
  - **The drain is drawn under the alert line whoever started it**, one row per agent, its last line for a minute. A
    drain started in a shell is answered in that shell.
  - **The last question** (background work that cannot be read, a conversation that cannot be resumed) comes only after
    a drain that this busmon started. Its lines are exactly the pairs the yes passes. `/drain` asks again after a no.
  - **`drain.ndjson` is not trusted:** every agent can write it. A malformed name or id drops its line, every text is
    filtered, and no command is read from it. The drain checks each pair again before it moves anyone.
  - **Who may use it:** the person, by the same check in busmon as in `agentbus` (`agentcaller.RefuseDrain`). It is
    defence in depth, not a boundary.
