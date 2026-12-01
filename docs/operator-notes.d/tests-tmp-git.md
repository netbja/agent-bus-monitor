- **A folder's trust key stops at `GIT_CEILING_DIRECTORIES`, as git does (tests-tmp-git).** `trust.Key`
  (agentbus up, start and busmon's trust line) never steps up into a folder that variable lists; a
  relative entry is ignored. The test binaries of `trust` and `cmd/agentbus` set it to the temp root,
  so an empty `/tmp/.git` (a sandboxed command's leftover) no longer makes `/tmp` every test folder's
  repository; the release-update gate builds the previous release's archive with `-buildvcs=false`.
