- **A retro row carries its scope and class (retro-peer-3).** The retro table needs a `scope`
  column (`project` or `general`) and takes an optional `escalate` column (`yes`).
  - `retro propose` checks a `general` row on the base. A row whose added text names this
    project, a path of the repository, an identifier of its code, its agents, a person, a bus id,
    a URL or a host is read as `project`; the row stores the kind of hit, never its value.
  - In agent-bus-monitor, the template source, a `project` row aimed at `skills/` or `roles/` is
    refused.
  - Each row's class (`bus.RetroClass`) is printed at propose, by `retro show` and in the
    person's ask: a removed or changed line, a weakening or check word, a protected file or word,
    a hidden character, a mixed-script word or any letter that is not ASCII (an accent too), an
    HTML character reference, an added comment, fence, `<details>`, raw HTML block or link
    reference, more than 3 sentences or 600 characters added. Markdown marks and HTML tags inside a word are removed before the word checks.
    Routing to the peers is the next step: every row still goes to the person.
  - Retros filed before this update have no scope: `retro show` prints none for them.
