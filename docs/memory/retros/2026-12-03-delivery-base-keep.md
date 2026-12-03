# Retro: delivery-base-keep (2026-12-03)

Applied by docs on branch `retro/delivery-base-keep`, from `agentbus retro show delivery-base-keep`, whose output follows unchanged. Row 1 was accepted by the person's typed yes and is applied, in its own commit with its trailers. `roles/coder.md` had changed since propose: `foryou-needs-master` added a sentence at the same place (#964). The proposal's anchor was unchanged, and both sentences are kept.

```text
retro delivery-base-keep · routed · owner coder · ask 1796257033933-0
Root cause: foureyes' reject 1796250595234-0. bootstrap's new "${keep[@]}" was an unbound variable under set -u on bash 3.2, stock macOS, so every new project's bootstrap died there. My shell tests ran only on this host's bash 5. The other own reject, 1796251761889-0, was reviewer-codex's sandbox refusing the disposable broker, not a fault in the change.
1. accepted (1796257530204-0) · skill · roles/coder.md · 2447ca028e3ab383ab1b2b97d1c750c3f5551362
   lesson: A change to a shell script runs under bash 3.2 (stock macOS) before its challenge: under set -u an empty array expanded is unbound there, so an optional argument goes through a scalar, ${v:+--flag "$v"}, never an array.
   change: In the paragraph "When master dispatches a task: implement it test-first", after its first sentence, add: "A shell script you change also runs under bash 3.2 (stock macOS, docker.io/library/bash:3.2): under set -u an empty array expanded is unbound there, so pass an optional argument through a scalar, ${v:+--flag "$v"}." No conflicting rule in the file.
   evidence: 1796250595234-0
   changed since propose (2f6edd318beeaff611c1f107e6a1cb4c3393be4c now): re-read the changed part before applying
```
