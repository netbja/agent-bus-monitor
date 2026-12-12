# Settings: closed sets chosen, never typed; notify-last.json that heals

Status: draft for review (architect, 2026-12-11). Task `config-notify-ux` (master's directive
1797016931987-0, from the person's typed message and his two screenshots of Settings >
Notifications). Base: `origin/dev` 578d6d7e.

Claims are marked: [code] read at the cited line, [probe] measured on this host, [inferred]
reasoned and not shown.

## 1. What the person saw

1. **Detail** took `summarycdcds` and **Events** took `…, for-youwqwD` while being edited. The
   reason ("want summary or full", "want a list of: …") appears beside the field, and the key's
   rule refuses the value at Enter.
   - Both keys are edited as free text. `notify.detail` has no `Options` and is not in busmon's
     `settingChoices`, so it falls to the line editor (`cmd/busmon/settings_ui.go:481-498`, the
     `default:` case) [code].
   - List keys are "edited as text separated by commas" by design (`config/keys.go:94-96`) [code].
   - For a text key, every rune is accepted. Only numbers and durations filter runes
     (`settingFieldRune`, `settings_ui.go:1313-1317`) [code].
2. **"last send unknown (notify-last.json cannot be read)"** for the target `bja-pixel`.

## 2. notify-last.json: the cause is worse than the display

**Probe (2026-12-11):** `~/.local/state/agentbus/notify-last.json` is **0 bytes**, mode 600, last
modified 2026-11-19 00:46 [probe]. The host crashed or rebooted on 2026-11-25, 2026-12-01 and
2026-12-01 (`last -x reboot`) [probe].

- `ReadLast` turns a file that does not parse, including an empty one, into the error
  "notify-last.json does not parse" (`notify/last.go:165-178`) [code].
- `UpdateLast` returns that error before `fn` runs and writes nothing (`last.go:188-203`) [code].
  So the file never heals.
- **The dispatcher's notification pass stops on it.** Its first `UpdateLast` (the sources, at
  `internal/dispatchsvc/notifychore.go:127-132`) returns the error, before `Decide` and before any
  send (`:146-160`) [code]. With `notify.on` set, this means **no notification has been sent from
  this host since the file went empty** [inferred from the code and the probe; no pass log read].
- Health reads it as **Unknown**, not as a failure (`health/notifications.go:52-53`) [code]. So
  nothing turned red.
- **Why it went empty:** `writeLast` writes a temporary file and renames it, with no `Sync` of the
  file or its folder (`notify/last.go:235-257`) [code]. A crash after the rename can leave a
  0-byte file on journaling filesystems [inferred]. The other state writers sync before the
  rename:
  - `backup/run.go:184` (the file) and `:197` (the folder) [code];
  - `notify/edit.go:428` and `:448` [code];
  - `bus/password.go:107` [code].

**Fix it now, without a build:** the person deletes the empty file. A missing file is an empty
record (`last.go:168-170`), and the next pass writes a good one. This loses nothing, since the
file holds 0 bytes. Master puts this to the person; no agent touches the person's state folder.

### 2.1 The self-healing read

Every writer goes through `UpdateLast`, which holds the host lock. The callers, from `grep -rn
"UpdateLast(" --include=*.go . | grep -v _test.go` at 578d6d7e:
- `cmd/agentbus/notificationscmd.go:148`;
- `cmd/agentbus/notifysetup.go:392` and `:497`;
- `cmd/busmon/notify_setup.go:294` and `:369`;
- `internal/dispatchsvc/notifychore.go:127`, `:147` and `:202`.

The heal goes there, and only there:
1. **Under the lock, a file that does not parse is set aside.** It is renamed to
   `notify-last.json.bad`, replacing an older `.bad`, so one is kept. The record starts empty and
   carries `reset: {at, why}` (a new optional field of `Last`). `fn` runs on it and the result is
   written. One read-modify-write, inside the lock that already serialises every writer
   (`last.go:18-20`).
2. **What the reset loses** is the targets' recent outcomes and their hour counts. For the rest of
   that hour, up to `notify.max_per_hour` more counted sends can go out [inferred from `Reserve`
   and `SentInHour`, `last.go:71-123`]. The reset line says so.
3. **`writeLast` syncs:** `tmp.Sync()` before the rename, then the folder, as `backup/run.go`
   does. This is the cause of the empty file, not only its symptom.
4. **Readers that do not hold the lock** (busmon's Notifications lines, `settings_notify.go:42`;
   health, `notifycheck.go:40`) never write. On a file that does not parse they say
   "notify-last.json is damaged; the next notification pass replaces it (kept as
   notify-last.json.bad)". With `notify.on` off, no pass runs: they say "… replaced at the next
   send or test".
5. **After a reset**, busmon and health show "record reset <when>: the old one did not parse (kept
   as notify-last.json.bad)" until the target's next outcome is recorded. Then the target's last
   send shows as usual.
6. **Health:** with `notify.on` set, a record that cannot be read **and** that the pass could not
   heal (a permission error, a full disk) is **Fail**, "nothing is sent: <error>", not Unknown.
   Unknown stays for "off" and for "not yet passed".

## 3. Closed sets in the registry

### 3.1 What exists

There are two mechanisms, and they overlap:
- **`config.Key.Options`**: a fixed list a page offers "never as free text" (`config/keys.go:105-109`,
  `config/options.go`). Busmon opens it as a filtered list under the row
  (`settings_ui.go:491-492`, `settings_list.go`). Today one key uses it: `person.language`
  (`keys.go:308`).
- **busmon's `settingChoices`** map: values picked with ←→ in an edit mode, Enter writing
  (`settings_ui.go:91-95`, `:589-600`). It covers sound.mode, display.theme, display.icons,
  sentinel.reload, compose.at_path, compose.context_key, display.graphs, display.rendering and
  display.date_format. `dispatch.self_repair` has its own row override (`settings_page.go:174`).

### 3.2 Every closed-set key

The search, at 578d6d7e, has two parts.
- `grep -n '"want ' config/keys.go` finds every refusal message of an inline or helper rule (74
  hits). It is run with `grep -n 'fileOneOf(\|fileNameList(\|fileBool' config/keys.go` for the
  helpers' callers.
- The registry also appends `quotaProviderKeys()` (numbers) and `soundFileKeys()` (a sound name
  or a path: open) (`keys.go:1061`).

The closed sets are in the table below. Every other hit is open, by the kind of its message:
- a number, size or percentage: 140, 447, 463, 545, 557, 570, 576, 717, 723, 787, 789, 796, 924,
  1041, 1269, 1309, 1312, 1321, 1330, 1336;
- a duration or an age: 347, 367, 415, 432, 735, 1031, 1165, 1221, 1361, 1363, 1429;
- a time window: 152, 338, 992;
- a name or a code: 288, 305, 319 (ISO code), 821 (a branch), 892 (an image), 951 (an age key);
- a key chord: 704;
- a path or a command: 921, 961, 1454;
- an open list: 399, 836, 876, 1050, 1052, 1066, 1094;
- `fileBool`: 1298;
- the helper bodies `fileOneOf` and `fileNameList`: 1439, `config/notify.go:65`.

The closed ones are in the table, `fileOneOf`'s callers (330, 353, 830, 840) included.

| Key (line) | Values | Today on the page |
|---|---|---|
| sound.mode (126) | player, bell, off | ←→ (settingChoices) |
| display.theme (155) | auto, dark, light | ←→ |
| display.icons (171) | off, nerd, agent-font | ←→ |
| display.graphs (187) | auto, block, braille, ascii | ←→ |
| display.rendering (203) | auto, fine, basic | ←→ |
| compose.at_path (213) | absolute, relative | ←→ |
| compose.context_key (223) | ctrl+o, ctrl+g, ctrl+k | ←→ |
| display.date_format (234) | relative, iso, clock12 | ←→ |
| person.language (307) | the language list | list (Options) |
| updates.auto (329) | notify, install | **text** (PersonOnly: the page refuses an edit, `settings_ui.go:500`) |
| updates.drain (352) | ask, off | **text**, PersonOnly as above |
| dispatch.self_repair (602) | on, off, shadow (dev only) | ←→ (row override) |
| **services.manager (674)** | auto, systemd, launchd, none | **text** |
| **delivery.forge (797)** | auto, github, gitlab, bitbucket, none, local | **text** |
| sentinel.reload (746) | on, propose, off | ←→ |
| delivery.single_approval (829) | off, small | **text** |
| delivery.same_provider_ok (839) | off, docs, small | **text** |
| broker.runtime (841) | docker, podman | **text** |
| broker.acl (858) | off, on | **text** |
| backup.schedule (897) | off, daily | **text** |
| **notify.detail (974)** | summary, full | **text** |
| sound.events (142), list | `RaisedSoundEvents` | **text, commas** |
| **notify.events (972)**, list | `NotifyEvents` | **text, commas** |
| **notify.quiet_exempt (994)**, list | `NotifyEvents` | **text, commas** |
| **notify.targets (970)**, list | the targets notify.toml names (a set busmon reads, `settingsMsg.targets`) | **text, commas** |

Hits that stay free text:
- `fileNameList` over an open set:
  - process names (399);
  - path globs (836);
  - role names (876, 1050, 1052). A role checklist from roles.toml is possible, but it is out of
    scope.
- The `want true or false` hit (1298) is `fileBool`. Bools already flip.

### 3.3 The registry declares, the page follows

- **Every key above declares `Options`**, with a label per value where the value is not plain
  words (e.g. `clock12` → "today 1:59 PM"). This includes the list keys: `List: true` plus
  `Options` means "a subset of these".
  - `notify.targets` is the one dynamic set. busmon supplies its options from notify.toml's targets,
    as a row override, because config cannot read notify.toml: notify imports config
    (`notify.SettingsFrom(r)`, `notifychore.go:149`) [code].
  - `dispatch.self_repair` keeps its row override for `shadow` (dev mode only).
  - `display.date_format`'s options are written in config. `quota.DateFormats` cannot be imported
    there, since quota imports config (`quota/config.go:15`) [code]. A test holds the two lists
    equal.
- **The file rule follows from `Options`** when a key declares no `file`:
  - a single value must be one of the options;
  - a list is a subset, no value twice (as `fileNameList`, `config/notify.go:54-75`).
  - The hand-written rules above are removed where they only test membership. Keys with an `env`
    rule keep it (sound.mode, display.theme, display.graphs).
- **busmon's `settingChoices` map goes.** The page reads `key.Choices()` for all of them.
- **The rule that keeps it so:** `TestEveryStringKeyIsClosedOrListedOpen`. It enumerates every
  `Kind: String` key of `config.Keys` (lists included, the appended generators included). Each one
  either declares `Options` or is named in the test's reviewed `openStringKeys` table, with the
  kind of its open value (the classes of §3.2: a name, a path, a time window…).
  - A new String key in neither place fails the suite. So a closed set cannot be added as text
    without a reviewer seeing it in that table.
  - For each key with `Options`: every option is accepted; a value that is not an option (the
    first option with `x` appended) is refused; and for a list, an option twice is refused.

### 3.4 How each kind is edited

| Kind | On the row | While open |
|---|---|---|
| Bool | Enter or Space flips and writes (today, `settings_ui.go:483-485`) | — |
| **2 options, not guarded** (compose.at_path, broker.runtime, backup.schedule) | Enter or Space writes the other value at once, like a Bool | — |
| **Guarded** (any number of options: notify.detail, broker.acl, dispatch.self_repair, sentinel.reload, delivery.forge) and **3 to 6 options** | Enter or Space opens the choice in place, `‹ summary ›` | ←→ **or Space** move to the next or previous value (nothing written); Enter writes; Esc leaves the file as it is |
| **More than 6 options** (person.language) | Enter opens the filtered list (today) | typing filters, ↑↓, Enter writes, Esc leaves |
| **List with options** (notify.events, notify.quiet_exempt, notify.targets, sound.events) | Enter or Space opens a checklist under the row: `[x] decision  [x] stall  [ ] for-you …` | ↑↓ move; **Space toggles**; Enter writes the checked values in the options' order; Esc leaves. No filter, so Space is never text |
| Free text (durations, hours, numbers, globs, a command) | Enter opens the line editor | live check (§3.5) |

- **Guarded keys** carry a new registry field, `Guarded: true`. These are the keys whose value
  sends data out or weakens a protection:
  - notify.detail `full` sends agent text to a phone;
  - broker.acl `off` drops the broker's ACL users (`keys.go:858`, editable on the page: not
    PersonOnly);
  - dispatch.self_repair `off` stops repairs;
  - sentinel.reload changes who restarts agents;
  - delivery.forge changes where PRs are opened.

  A guarded key is never flipped by one key. Space is busmon's fold key on Now and Plan, and a
  stray press must not turn the ACL off. It always opens the choice, and the value shown is
  written by Enter. A test pins the list: `TestGuardedKeys` names each one.
- **PersonOnly keys are not edited on the page** (`settings_ui.go:500`): updates.auto,
  updates.drain, delivery.single_approval and delivery.same_provider_ok. They declare `Options`
  for the rule and the help, and Enter on their row keeps today's "edit config.toml yourself".
- In the open choice, nothing is written while moving. An intermediate value would apply live:
  `notify.detail = full` sends agent text, and `dispatch.self_repair = off` stops repairs. One
  Enter writes the value shown.
- **A value in the file that is not an option** (a hand edit, an old release) shows in the
  checklist as `[!] for-youwqwD: not a known value, dropped when you press Enter`. For
  `notify.targets`, a name notify.toml lacks shows as `[x] old-phone (not in notify.toml)`: checked,
  since that rule takes any valid name, and the person unchecks it.
- An empty checklist is written as `[]` when the key's rule takes it (`fileNameList` does,
  `config/notify.go:56-73`). The row then says what that means ("nothing is sent" for
  notify.events), from the key's help.

### 3.5 Free text: live check and an example

- **The key's own rule runs at every change** in the line editor. Under the field, either:
  - `✓ 22:00-07:00` with what it means ("quiet from 22:00 to 07:00, local time"); or
  - the reason, as today but before Enter.
  - Enter on a refused value writes nothing (today). Esc leaves.
- **`Key.Example`**, a new registry field, is the example shown under an empty or refused field:
  "e.g. 22:00-07:00, or empty for none" (notify.quiet, sound.quiet, updates.window) and "e.g. 90s,
  2m, 1h" (durations; derived from the Kind when unset).
- Rune filtering stays as it is for numbers and durations (`settingFieldRune`).

### 3.6 Keys (busmon `cmd/busmon/keys.go`)

- **Existing bindings:**
  - The settings page's Enter and Space are one binding, `ActOpen` (`keys.go:491`).
  - Space's other bindings are Now's fold (`:285`) and Plan's fold-all (`:286`), panels only, never
    on the settings page.
  - ← on a key row returns the focus to the groups (the page's focus line: "← or tab: the
    groups"). That is why ←→ cycle only inside an open choice, as today (`settingsEditKey`,
    `settings_ui.go:589-600`).
- **New:**
  - Space inside an open choice moves to the next value;
  - Space inside a checklist toggles the entry under the cursor.
  - Both apply only while the editor holds the keys (`s.edit` set), before any page binding.
  - The help line of `keys.go:491` names them.
- **Tests:** `settings_input_test.go` and `settings_list_test.go` gain a case each. The keys' help
  test reads `:491`'s new text.

## 4. Build steps (each one PR, `go test ./...` capped)

1. **notify-last.json heals (§2.1).** Do this first: it restores sending.
   - `UpdateLast` sets aside a file that does not parse; the `reset` field; `writeLast` syncs.
   - Busmon and health say damaged or reset; health Fail when the pass cannot heal.
   - Tests:
     - a 0-byte file and a `{` file: one `UpdateLast` writes a good record, keeps `.bad` and
       carries `reset`;
     - two writers at once heal once (the lock);
     - a pass after the heal sends;
     - a read-only reader never writes;
     - health is Fail with `notify.on` and an unreadable folder, Unknown with `notify.on` off.
2. **Options in the registry (§3.2, §3.3).**
   - Declare `Options` on every key of the table; file rules from `Options`; remove
     `settingChoices`; `TestEveryStringKeyIsClosedOrListedOpen`, `TestGuardedKeys`, the `Guarded` field; the date-format equality test.
   - Tests: every key accepts each option and refuses another word, as its old rule did (a table
     test over the old messages).
3. **The page's editors (§3.4, §3.6).**
   - Two-option flip; the cycle with Space; the checklist; values that are not options shown.
   - Tests:
     - compose.at_path flips with one Enter; notify.detail and broker.acl open a choice, and Space
       then Esc writes nothing;
     - in a 3-option choice, Space twice then Esc writes nothing;
     - in the checklist, Space toggles for-you and Enter writes `decision,stall,fail,blocked,prompt,for-you`;
     - a `for-youwqwD` in the file shows `[!]` and is gone after Enter;
     - a target not in notify.toml stays checked until unchecked.
4. **Live check and `Key.Example` (§3.5).**
   - Tests: `22:00-07:00` shows ✓ as it is typed; `25:00` shows the reason before Enter; an empty
     field shows the example.

Steps 1 and 2 are independent; 3 after 2; 4 after 3.

## 5. Out of scope

- Role-name lists as checklists from roles.toml.
- PersonOnly keys stay refused on the page (`settings_ui.go:500`). They only show their options
  in the help.
- backup-last.json already syncs (`backup/run.go:184-197`) and keeps its "cannot be read" line.

## 6. Question for the person (through master, in French)

**Q1.** Pour un réglage à deux valeurs sans enjeu de sécurité (chemins @ absolus/relatifs,
docker/podman, sauvegarde off/daily), Entrée ou Espace :
1. **bascule et enregistre aussitôt, comme on/off (recommandé)** ;
2. ouvre le choix, ←→ ou Espace pour changer, Entrée pour enregistrer (comme pour trois valeurs ou
   plus).

Dans les deux cas, les réglages sensibles (Detail summary/full, ACL du broker, auto-réparation,
redémarrage par sentinel, forge) s'ouvrent toujours en choix, et seule Entrée enregistre : une
touche Espace égarée ne peut ni couper l'ACL ni envoyer le texte des agents sur le téléphone.
