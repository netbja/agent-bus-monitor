- **A plan task finds its own work; one open request per task (plan-lifecycle step 1c-1).** `plan.Links` finds a
  task's work by the first rule that finds one: the requests sent with `--plan <task>` (oldest first), then the items
  `agentbus plan attach <task> req:<task>|pr:<n>` tied to it (master's, recorded on the task's fact), then its `board`
  field, then a board entry named as the task. A second `request send --plan <task>` is refused while another request
  for that task is open ("add a step to it (request step), or close it first"); one sent after it is done is a rework.
  Derive does not read the links yet: its done rules change in step 1c-2.
