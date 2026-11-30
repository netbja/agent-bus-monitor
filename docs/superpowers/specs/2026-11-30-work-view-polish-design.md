# busmon Work view polish (work-view-polish)

Status: r1, design note before the build. Source: the person's typed request (idea i29), relayed by
master on 2026-11-30 after v0.35.0. Base: origin/dev. The Work tab's Kanban is `cmd/busmon/work_kanban.go`.

## 1. What changes

- **Columns.** Each column has an accent on its header and on its cards' left border: For you amber
  (RoleAttention), In progress green (RoleOK), Next blue (RoleDone, the theme's blue), Ideas dim
  violet (a new RoleIdea: dark `#8B7FC7`, light `#6D5BB5`, 16 colours `purple`). An empty column
  draws its header and border in RoleDim.
- **Cards.** The title is the first line, bold and bright; the agent and the `#tag` are a dim second
  line. An agent's name is a badge in a stable colour: a fixed table for the known roles (master,
  coder, foureyes, reviewer-codex, architect, docs, sentinel), else a hash of the name into four
  non-alert hues. Colour is on the text only, so NO_COLOR reads the same words.
- **In progress.** A card shows its stage, `build › review › merge`, from its request (accepted:
  build, review: review, approved or in the merge queue: merge), the current stage bright and the
  others dim, then its age dim. A card whose request has a progress bar (tui-rendering §4.4) keeps
  the bar in place of the stages.
- **Ideas.** One compact line each, the title alone: no "idea" or "note" word.
- **Motion** (`display.motion`, Bool, default on; off disables all of it, the person's):
  - a spinner on each in-progress card that is working;
  - a 1 s highlight on a card that changed column, and on a column header whose count changed;
  - a slow pulse (2 s) on For you's header while it holds anything.

  A motion tick of 250 ms runs only while the Work tab is on screen, motion is on, and something
  moves; otherwise none, so an idle busmon does no extra work. With NO_COLOR the highlight is bold
  and the pulse bold/plain; the spinner turns as is.
- **Fallbacks.** The 256- and 16-colour palettes take each role's own fallback; the no-colour palette
  none. Goldens run with motion off; the motion's frames are unit-tested.

## 2. Steps

1. Column accents, the empty column dimmed, the card hierarchy, the role badges, Ideas compact;
   goldens.
2. The in-progress stages and age; goldens.
3. `display.motion` (config/keys.go), the motion tick, the spinner, the highlights, the pulse; tests.

Each step is its own PR from origin/dev.
