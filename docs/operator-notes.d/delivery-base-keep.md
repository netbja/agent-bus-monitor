- **A template's `[delivery] base` survives every rewrite (delivery-base-ui step 1):**
  `TemplateTeam` writes the table after `working_dir`, laid out as a person writes it by hand. `agentbus
  start`'s `regenerate` passes the base on, and `bootstrap`'s `write_template` passes `roles template
  --keep-base <template>`. A template holding only that table counts as unedited again, so
  `agentbus start` changes its team instead of refusing "edited by hand". **An undecodable
  template now stops `bootstrap new`** (and so `agentbus start`'s team change), naming the file and
  leaving it as it was: fix or move the file aside, then rerun. Before this, bootstrap overwrote it.
