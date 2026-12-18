- **busmon's palette follows the Board v3 brief (board-v3-plan §2.3).** Dark: Accent `#61AFEF`,
  Attention `#E5C07B`, Error `#E06C75`, Muted `#929AA5`, Line `#46505E`; Plan's frame is violet
  `#A78BFA` (rose before), and Review drawn inside Plan has its own role, `RolePlanReview`
  (`#9DA7F5`). Light takes One Light's hues where they keep contrast; every role stays readable on
  the selection, so three provider hues moved a shade. A colour is written in `theme.go` only:
  `TestColoursAreWrittenInTheThemeOnly` fails on a `#RRGGBB` literal in any other busmon file.
