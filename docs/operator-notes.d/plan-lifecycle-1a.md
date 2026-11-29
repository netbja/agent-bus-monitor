- **An approval names its head (plan-lifecycle step 1a).** `agentbus verdict … approve` with no `--head` is refused:
  "an approval names the head it read: --head $(git rev-parse HEAD)"; a reject may still omit it. A mission subject
  (`mission:<change>/<id>@<full sha>`) names its own head: with no `--head` the verdict records that sha, and a
  `--head` that differs is refused. The conductor's review challenge, the skills' and roles' verdict lines and the
  help example now carry `--head`; `TestVerdictLinesNameTheHead` fails on any new approve line without it. Older
  verdicts with no head are never rewritten.
