- **A yes given in busmon works on the native broker** (to a merge, a promotion, a drain, an install, a retro). It was refused there, with the advice to turn
  `broker.acl` on, which changes nothing for that broker. The broker now looks at the process that writes a yes and takes it from the person's own busmon or agentbus alone.
  - **After the update, run `agentbus broker restart`** if busmon says that the broker is older than its check, and close and open again a busmon from before it: one started in a
    desktop session is refused (`hides what it is`).
  - It refuses what runs under an agent, also one that agentbus did not start (`claude`, `codex`, `kimi`, `grok`, `agy`), and names why: `only the person writes mergeyes:…, and the
    process that asks (pid 4242) runs under claude`. Open busmon in a terminal of your own. Through an ssh tunnel to the broker no yes passes: run busmon on that machine.
  - `agentbus restore` of a native project, and the script that moves a project, are refused the same way: run them from your own terminal.
  - The broker reads the registered agents of every project to answer. So **one project whose file is damaged refuses every yes**, in all projects, and the refusal
    names it. Restore it, then give the yes again: `agentbus restore <archive> --project <p> --force`. Its file does not stand in the way of its own restore.
    With **two damaged or more**, each refuses the other's restore: `agentbus broker stop`, move the files `<p>.db*` of all but one to another folder, `agentbus broker start`, then
    restore them all. The refusal gives the file's path; the folder is `$XDG_DATA_HOME/agentbus/broker/`, `~/.local/share/agentbus/broker/` when that variable is not set.
  - **A file that is not damaged and does not open** refuses every yes and every restore, its own too, even when it is the only one:
    - `a newer agentbus wrote it`: update agentbus to that build or a later one, then `agentbus broker restart`. Nothing is to be restored.
    - `a newer agentbus wrote it`, and the older build must stay: `agentbus broker stop`, move the `<p>.db*` of **every** such project to another folder, `agentbus broker start`, then restore
      each from an archive that this build made. What was done since that archive stays in the files moved away, for the newer build.
    - `its format is …, this agentbus reads …` (an older build wrote it): the same two ways, with that older build or a build that reads its format.
    - any other reason (`input/output error`, `permission denied`): the file may be whole. Mend the disk or its rights, then `agentbus broker restart`. Move it away as above only if that fails.
  - It stops an agent that takes your yes on itself, not a hostile program of your own account, which can write the project's file. And **it does not see an agent that opens busmon in
    your own tmux**, in a window of the server you started: that busmon has your variables and your terminal above it, and passes for yours.
