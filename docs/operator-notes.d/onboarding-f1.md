- **The onboarding's grade is read by Go (onboarding step f1, §4.3, §11.1).** `agentbus init grade
  [--at <commit>] [--json]` grades the loaded plan: the newest verdict on `grade:<project>-<plan>`,
  `BUILD.md` read at that verdict's head (the graded commit), each DoD item by its id. An agent item
  passes only with its line `dod-<k> check: <its check> => exit 0 at <the verdict's head>`; a manual
  item (`person: …`) only with the person's typed `passes` to its current question, whose id
  (`grade-` + 16 hex) binds the project, plan, graded commit, item id, text and check, so an earlier
  grade's pass never counts; `fails` is fail, `criterion is wrong` is criterion-wrong; no line or no
  reply is `missing`. The grade passes only when the verdict approves and every item passes; exit 0,
  else 1, 2 on a read error. `--at` grades a commit before its verdict, to read the manual items'
  question ids (`items[].qid`). `init status` shows the grade, and its disagreement check now uses it;
  `init wrap-up` refuses unless the grade passes (an approve alone no longer does). The end-to-end
  acceptance test is step f2, after `init keep` and `init mac` (step d3).
