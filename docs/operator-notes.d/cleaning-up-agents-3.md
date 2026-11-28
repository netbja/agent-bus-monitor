- **A holder build that no longer answers (cleaning-up-agents step 3, spec §6.1).** `health holder` now names the
  agents of a build no holder answers whose process is gone and not done: `holder build <K> gone: 2 agent(s): docs
  lost, architect stopped`, each with the presence `agents-lost` judges. It warns when one is lost (or its presence
  could not be judged), and is ok with the line when all stopped; a parked or running agent is not counted. It is
  read only while a holder answers: with none, the fail says so. Who is told (§6.2) comes with step 4.
