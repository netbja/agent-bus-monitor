- **A setting with a fixed set of values declares it in the registry** (config-closed-sets step 2):
  `config.Key.Options` on every closed key (notify.detail, the event lists, services.manager,
  delivery.forge, broker.acl…), and the file rule follows from it when the key has none of its own
  (a value among the options; a list a subset, none twice), with the same "want …" refusal as
  before (dispatch.self_repair's now reads "shadow (development mode only)"). busmon's own list of
  ←→ choices is gone: the page cycles the key's options when there are 6 or fewer and the key is no
  list, so Settings > Notifications > Detail is now chosen (`‹ summary ›`), no longer typed. A new
  String key must declare `Options` or be listed, with the kind of its value, in
  `openStringKeys` (`TestEveryStringKeyIsClosedOrListedOpen`); `Guarded` marks the keys a page must
  never flip on one key press (`TestGuardedKeys`; the page's use of it is step 3).
