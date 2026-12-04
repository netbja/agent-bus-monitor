- **A person task can say what to run: `command`, shown as "Run:"** (plan-lifecycle-5, §A6). A
  plan file's `person` task may carry `"command": "<the exact command>"`, one line of 1 to 200
  printable characters; `plan draft` refuses it on any other task, and refuses control,
  format (bidi, zero-width) and other invisible characters in it. `plan show` prints it under the
  task (`Run: …`, and `run` in `--json`), `summary`'s Plan line after "waits for you", and
  busmon's plan task page as a Run row, only while the task waits for the person. A wait the
  plan did not write gets a derived command (`plan.PersonCommand`): a merge with a PR is `gh pr
  merge <n>` on GitHub and the PR's URL on GitLab or Bitbucket (delivery.forge and the checkout's
  origin, its host, owner and repository plain `[A-Za-z0-9._-]` or no URL; nothing on a forge with
  no request page, or with no checkout on busmon's machine); an
  open ask is "answer in busmon: For you, ask <id>" and `agentbus answer <id> <question> --choice
  <label>`. Nothing is run for the person: the command is text to read, from a plan the person
  approved.
