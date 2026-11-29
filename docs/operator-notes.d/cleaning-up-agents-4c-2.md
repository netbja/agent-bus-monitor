- **A holder build lost tells master once, after the orphan pass (cleaning-up-agents step 4c-2, §6.2).**
  The merge queue's pass, after closing and blocking orphan requests, reads the holder's evidence: a build
  no holder answers (episode `<K>@gone:<its agents' newest proof>`, so a loss after the build came back
  is told again), or one whose holder restarted after an agent's last proof (`<K>@<socket start, Unix s>`). When it leaves an agent lost, or concerns a request (one still open, one
  §8 blocked, one §8 closed since the agent's last proof), master gets one waking directive per episode
  (mark `holderlost:<K>`, and per agent named `holderlost:<K>:<agent>:<ident_ts>`, set in the same script): each agent with its presence, its requests and what §8 did, and the line that
  brings it back (`pop <a> --resume <session>`, or the required role's own way back). A loss whose agents
  all stopped owing nothing tells nobody. With master lost too, the person is told once
  (`holderlost-person:<K>`). `popStranded` skips only an agent named, as it is now, in a told loss (its own mark); stale marks are
  dropped (an agent's once it is another incarnation or gone, a build's once nothing carries its key). It now
  judges any tier but a required one (the roles manifest read at each pass; unread, only pops), never
  master, never a snapshot without a tier; a boot role is never ended there. The holder evidence now
  carries each answering build's socket start (`HolderBuild.Started`). A planned switch's quiet notice
  comes with step 7.
