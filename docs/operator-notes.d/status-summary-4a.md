- **A person's question or note never grants authority (status-summary step 4a).** A cmd entry may carry
  `intent=question` or `intent=note` (busmon's compose modes, a later step). `subscribe --drain` JSON gains
  `intent`, `context` (a chip's `<kind>:<id>`) and `draft_by`, additive in v1; `--brief`, `thread` and `history`
  prefix `[question: answer only]`, `[note]`, `[draft by <name>]` and append `[context <kind>:<id>]`. Any other
  intent value present, an empty one included, reads `unknown`, never as no intent. `bus.Event.Actionable()` (typed
  and no intent at all) is the one authority test: `TypedApproval` refuses a reply with an intent, and a test holds
  every other `.Typed` reader to a reviewed list. The answer guard skips a note and counts a question.
