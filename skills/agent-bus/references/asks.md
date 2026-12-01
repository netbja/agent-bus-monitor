# Questions to the person: the ask format and the `--needs answer` report

Moved unchanged from [SKILL.md](../SKILL.md), which keeps the rule that every question goes through an ask.

question tool of its own. The format is the one the Superpowers plugin uses for its questions:

- **One decision per question**, with a short title (`header`) and one or two lines of `context`.
  Ask one at a time; put several in one ask (tabs, up to 6) only when they are independent.
- **2 to 4 options**, each a short `label` and a one-line consequence (`description`), numbered by
  busmon; **exactly one** has `"recommended": true`.
- A last **Other... (type your answer)** is added by busmon itself: do not write it as an option.

```json
{"title": "Merge order", "questions": [{"id": "order", "header": "Merge order",
  "question": "Which PR merges first?", "context": "Both touch config/keys.go.",
  "options": [{"label": "#701 first", "description": "Smaller, no rebase needed", "recommended": true},
              {"label": "#702 first", "description": "Unblocks the release, #701 rebases"}]}]}
```

**When you need a decision you cannot make yourself** (a choice between ways out, a design option),
report it to master with `--needs answer`. Never leave it inside a status report or a `notify`:

```bash
agentbus report <self> --to master --needs answer "<the question>. A (recommended): … B: …"
```

- **One question per report**, so master can turn each into its own ask.
- **The options are in the text**, two to four, each with its consequence, one marked recommended.
- The report hands the question to master; master's `agentbus ask` is what puts it in front of the
  person, in For you and triage. A decision buried in a status report is not read as a question, so no
  ask follows and it never reaches the person (it did not, once, on #787).
