- **A profile may follow its model's line: `follow = "generation"` beside an exact `model` (model-follow §3-§5, step 2).**
  The `model` is the floor. Each launch reads the model table and runs the highest listed id of the same
  prefix, codename, variant and generation (`gemini-4-hydrogen-high` → `gemini-4.1-hydrogen-high`); a new
  generation or codename is only held, never run. If the table cannot say (missing, failed or older than
  7 days), the launch runs the floor. If the floor is gone and nothing follows it, the role's first
  `fallback_profiles` entry runs, on every launch, else the launch is refused with what to do. The launch
  says each of these on stderr (`note: model-follow: …`). `follow` is refused with `tier`, without `model`,
  or on a client alias (`opus` already follows). A `tier` profile may add `family = "gemini"` (one of
  claude, gemini, gpt, grok, kimi), so agy's google tier never resolves to a Claude row; `models check`
  judges it the same way. Gemini rows now have tiers: `-low` fast, `-medium` workhorse, the other levels
  frontier; flash rows keep theirs. `roles doctor` and `swap --back` read a `family` tier and a follow profile
  as the launch runs them, a fallback launch on its fallback's model. The hourly `model-catalogue` check still
  judges a follow profile as a pinned model (its `newer` when the line moves is expected) until step 4. No
  shipped profile sets `follow` yet (step 5). The person's typed yes and the audit line come with step 3.
