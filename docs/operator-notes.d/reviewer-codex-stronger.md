- **reviewer-codex runs on `gpt-6.3-astra`, openai's frontier model, at high effort** (the person,
  2026-12-22), through a profile of its own, `codex-review-frontier`. The effort is pinned because Codex's
  default for that model is `low`. Sandbox, approvals and Codex rules file are unchanged. A review uses more
  of the openai windows (`agentbus quota`). The concierge's fallback stays `codex-review`, on `gpt-6-luna`.
  A running reviewer-codex changes at its next launch.
