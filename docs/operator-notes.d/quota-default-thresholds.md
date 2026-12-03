- **The quota thresholds default to 80 / 90 / 95 (quota-default-thresholds, the person's answer of 2026-12-03).**
  - **What changed:** `dispatch.quota_warn` 85 → 80, `dispatch.quota_drain` 85 → 90, `dispatch.quota_hold` stays 95.
    Every installation takes them at its next update. Values set in `config.toml` (yours, a project's, a provider's)
    are untouched.
  - **An unset drain:** before, it followed the warning. Now it is 90, raised to the warning and lowered to the hold
    in force. A warning set alone at 95 drains at 95, in order, with no fallback to the defaults. A hold set alone at
    85 drains at 85. Only a warning above the hold still breaks the order (the dispatcher then uses 80 / 90 / 95,
    logged once). A provider's own warning or hold moves its own unset drain the same way.
  - **On this host:** `dispatch.quota_hold = 85` in `config.toml` gives 80 / 85 / 85, and busmon's suggestion line
    says drain and hold fire together.
