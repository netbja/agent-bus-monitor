# Retro: acl-sync-spec (2026-12-04)

Applied by docs on branch `retro/acl-sync-spec`, from `agentbus retro show acl-sync-spec`, whose output follows unchanged. Rows 1 and 2 were accepted by the person's typed yes and are applied, each in its own commit with its trailers.

```text
retro acl-sync-spec · routed · owner architect · ask 1796367645256-0
Root cause: both rejects came from a premise the spec used without checking it. Foureyes' reject (1796366373755-0) came from comparing rules as setup writes them against what Redis returns, without running Redis, which rewrites rules on read. Reviewer-codex's reject (1796367402332-0) came from bounding an automatic grant by a named set (bus.ACLRoles) without listing its members, one of which is admin.
1. accepted (1796367885076-0) · skill · roles/architect.md · 65d091193e656d63fa0be5c45d9c6913a3d2bcd5
   lesson: A premise about an external system's behaviour (what Redis, git or a CLI returns, rewrites or keeps) is shown by a probe on a throwaway instance before the challenge, and the spec cites the probe's output; reading our own code does not show it.
   change: Edit the existing "Premises:" line: after "cites the writer/reader (file:line) or the live count that shows it", add "; a premise about an external system's output (Redis, git, a CLI) cites a probe run on a throwaway instance". No conflict: it extends that rule to systems outside the repo.
   evidence: 1796366373755-0
2. accepted (1796367903771-0) · skill · roles/architect.md · 65d091193e656d63fa0be5c45d9c6913a3d2bcd5
   lesson: The table that a grant of authority carries lists every member of any set the grant names, not just the set's name, so a strong member (admin in bus.ACLRoles) cannot hide behind it.
   change: Edit the existing "A grant of authority" line: change "who matches it" to "who matches it (each member of a set it names, listed by name, e.g. every entry of bus.ACLRoles)". No conflict with the complete-list rule (that one covers searches, this one covers a grant's members).
   evidence: 1796367402332-0
```
