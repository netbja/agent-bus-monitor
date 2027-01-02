# Retro: bus-ease-reread (2027-01-02)

Applied by docs on branch `retro/bus-ease-reread`, from `agentbus retro show bus-ease-reread`, whose output follows unchanged. The one row was accepted (entry `1798907302608-0`) and is applied with its trailers.

```text
retro bus-ease-reread · routed · owner architect · ask 1798906716087-0
Root cause: the spec listed the command lines that another build starts from two searches written for direct exec calls (reject 1798905193890-0), so calls held as argument lists for a runner were never seen, because the searches followed one way of writing a call and not every way a call is made.
1. accepted (1798907302608-0) · skill · roles/architect.md · bfb9a844f641cb8d77b1d062382d83791b7e0518
   lesson: A caller list built on one call syntax misses runner argument lists, shell scripts and the older version that calls the new one
   change: add one rule after "A list called complete", which asks for the search but not for what it must cover; no conflict
   evidence: 1798905193890-0, 1798905339072-0
   scope general; class: no rule matched (routing to the peers comes later: you decide)
   digest: 9ace3c2aabe44170a8e65956f068e70150fd1ba18c147119c665efe1be3b48a9
   | diff --git a/roles/architect.md b/roles/architect.md
   | --- a/roles/architect.md
   | +++ b/roles/architect.md
   | @@ -71,2 +71,3 @@
   |  A list called complete (every reader, caller, writer) states the search that built it (the command and the base sha) and places each hit in the list or excludes it with a reason.
   | +A list of who calls a command covers each way a call is written: a direct exec, an argument list handed to a runner, a shell script. It includes an older installed version that calls the new one during an upgrade.
   |  A safety rule proving a negative from outside its owner (nothing running, idle) lists the sources it cannot see; after two review rounds each find a new unseen source, the next revision moves the decision to a fact the owner writes at a clean boundary, not another check.
```
