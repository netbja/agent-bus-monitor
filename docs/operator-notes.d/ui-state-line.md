- **busmon's second line is the state line, on every page** (ui-state-line, mock-up E): the services on
  the left, the quotas on the right. The first line keeps the project, what waits for you, the pause, the
  pilot, the notices, the theme switch and the clock. No row is added.
  - **Signs:** `●` fine, green and still; `!` look at it, with a word; `?` not measured; `–` off or not
    started. There is no check mark. While the bus is down, every other service reads `?`; while the
    dispatcher does not run, Health reads `?` even if its last words were "2 to do".
  - **Quotas:** a held provider says `back HH:MM` after its figure (this replaces `‖ held by quota …`), with
    its day when that is not today (`back tomorrow 14:00`, as `display.date_format` writes it); an old reading
    says `45m old`, a forecast `~2h10 left`. With the bus down the last figures stay, without colour.
  - **When room is short, these go in order:** the icons, the bars, the forecast, the age and a run's tests, all
    but each provider's fullest window, the fine services (`● 3 others`, its dot grey when one of them is), the
    problems' words, the services' names but the problems' (`● 2  ? 1`), then the least used providers. A held
    provider goes last.
  - **The alert line** also says a broker that does not answer (first), and missions that failed, gave up or do
    not run. A health check "to do" is not broken: it has no alert.
  - **On a terminal under 12 rows** the header is one line: the services' short form, and each provider's fullest
    window as far as there is room. A problem named there keeps its click and its label; a count has none.
  - The lsp badge is unchanged (`lsp go`): it takes free room only, after the services.
