- **A yes given in busmon works on the native broker** (to a merge, a promotion, a drain, an install, a retro). It was refused there, with the advice to turn
  `broker.acl` on, which changes nothing for that broker. The broker now looks at the process that writes a yes and takes it from the person's own busmon or agentbus alone.
  - **After the update, run `agentbus broker restart`** if busmon says that the broker is older than its check.
  - It refuses what runs under an agent, also one that agentbus did not start (`claude`, `codex`, `kimi`, `grok`, `agy`), and names why: `only the person writes mergeyes:…, and the
    process that asks (pid 4242) runs under claude`. Open busmon in a terminal of your own. Through an ssh tunnel to the broker no yes passes: run busmon on that machine.
  - `agentbus restore` of a native project, and the script that moves a project, are refused the same way: run them from your own terminal.
  - The broker reads the registered agents of every project to answer. So **one project whose file is damaged refuses every yes**, in all projects, and the refusal
    names it: restore or delete that project, then give the yes again.
  - It stops an agent that takes your yes on itself, not a hostile program of your own account, which can write the project's file.
