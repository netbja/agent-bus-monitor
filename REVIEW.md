# REVIEW.md: how changes to agent-bus-monitor are reviewed

## Rules for a reject

- A `logic` reject names the input, the expected outcome and the actual one, so the author writes the failing test first.
- A `design` reject names the interface it wants changed and every caller that changes with it.
