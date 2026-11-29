- **A plan task's done is derived from its linked work (plan-lifecycle step 1c-2).** A merge task whose work was found by
  `--plan` provenance or `plan attach` is done when nothing linked is open, its newest request is merged (`merged`, or
  `closed_on_merge`) and approved at that merged head: any verdict at that head counts, whatever its subject, and a
  reject there wins; an old approval with no head counts only on the request's own name or PR, once merged ("approval
  names no head"). `plan done` is refused on such a task ("<task> has linked work: its state comes from it") unless
  every linked request is done with no recorded commit; an earlier `plan done` stands until newer linked work shows the
  task unfinished. Tasks found by their `board` field or id are derived as before.
