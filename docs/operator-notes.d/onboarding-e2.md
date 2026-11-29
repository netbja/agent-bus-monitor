- **The roles know an onboarded project (onboarding step e2).** In a repository with `docs/onboarding/state.json`
  on its base, the coders run BUILD.md's "How to verify" command first, report a red check before changing
  anything, never weaken a task's check, quote it in the PR, and finish a `merge: false` task with
  `request done --commit`. The reviewers run the task's check themselves, approve only on `exit 0` and record
  the line `check: <check> => exit <n> at <head>` with `--head`. Master loads an onboarding plan only after your
  typed yes, asks the architect for the grade at 100%, and delivers `onboard/<project>` after the load. Each
  agent reads it at its next launch.
