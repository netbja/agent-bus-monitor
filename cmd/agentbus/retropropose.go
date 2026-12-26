package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/internal/busarchive"
	"github.com/netbja/agent-bus-monitor/service"
)

// retro step 2 (self-improving loop §4-§7): propose, show, rejected,
// route, withdraw and close. The bus holds the record and the checks that
// need it (bus/retros.go); git, the archive and the file's text are read
// here.

// gitFile is a target file on the delivery base: its blob id and line
// count, or absent.
type gitFile struct {
	Blob   string
	Lines  int
	Exists bool
}

// retroPlusBus is what step 2's verbs need of the bus.
type retroPlusBus interface {
	RetroPropose(ctx context.Context, r bus.RetroRecord, cap int, dayStart int64) (bus.RetroRecord, error)
	Retro(ctx context.Context, task string) (bus.RetroRecord, error)
	RetroOutcomes(ctx context.Context, task string) ([]bus.RetroOutcome, error)
	RetroRoute(ctx context.Context, task string) (string, error)
	RetroWithdraw(ctx context.Context, task string) error
	RetroClose(ctx context.Context, task string, pr int) error
	RetroRejected(ctx context.Context, file string) ([]bus.RejectedRow, error)
	RetroUnreject(ctx context.Context, task string, n int) error
	RetroAccepted(ctx context.Context, rec bus.RetroRecord, n int) error
	RetroApplicable(ctx context.Context, rec bus.RetroRecord, n int) (bus.RetroRow, error)
	EntryExists(ctx context.Context, id string) (bool, error)
}

// retroPlusDeps are step 2's dependencies: Git reads a file on the base,
// Archived says whether the history archive holds an id, Setting reads a
// project int setting, Now is the clock (the cap's day).
type retroPlusDeps struct {
	Git func(file string) (gitFile, error)
	// ApplyCheck checks that patch applies to file on the base (git apply
	// --cached --check on an index read from origin/<base>): retro propose
	// refuses without it.
	ApplyCheck func(file, patch string) error
	// §7.1's scope check (retroscope.go): the project's name, a path that
	// exists on the base, a whole word git grep finds on the base, the
	// project's own agents (not roles of roles.toml), the person's names.
	// TemplateSource: this repository is the template source (§7.2).
	Project        string
	OnBase         func(path string) bool
	GrepBase       func(word string) bool
	ProjectAgents  func(context.Context) ([]string, error)
	People         func() ([]string, error)
	TemplateSource func() bool
	// Repo is the checkout retro apply branches and commits in.
	Repo     retroRepo
	Archived func(id string) bool
	Setting  func(name string) int
	Now      func() time.Time
	ReadFile func(name string) ([]byte, error)
	// Replies reads a retro ask's reply entries from the history archive
	// (bus.SetApprovalArchive): a reply trimmed from the stream still proves
	// the person's yes (foureyes on r1).
	Replies bus.ApprovalArchive
	// ProveMaster proves the caller is master's own process (callerIsRole):
	// retro unreject refuses without it (reviewer-codex on retro-yes-parser).
	ProveMaster func(ctx context.Context) error
}

// retroDestination is bus.RetroDestinationFile: propose checks it here,
// apply again in bus.RetroApplicable.
func retroDestination(dest, file string) bool { return bus.RetroDestinationFile(dest, file) }

var patchHeadRE = regexp.MustCompile(`(?i)^(?:#+\s*)?patch\s+(\d+)\s*:?\s*$`)

// retroPatches cuts the patch blocks out of a retro file (retro-peer §4.1):
// a "Patch <n>:" line (a heading may carry it), then a fenced block whose
// lines are row n's exact patch, up to a line that is only the closing
// fence. It returns the patches by row and the file's other lines.
func retroPatches(text string) (map[int]string, []string, error) {
	patches := map[int]string{}
	var rest []string
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		m := patchHeadRE.FindStringSubmatch(strings.TrimSpace(lines[i]))
		if m == nil {
			rest = append(rest, lines[i])
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if _, dup := patches[n]; dup {
			return nil, nil, fmt.Errorf("retro: two patches for row %d", n)
		}
		i++
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i == len(lines) || !strings.HasPrefix(lines[i], "```") {
			return nil, nil, fmt.Errorf("retro: patch %d is not followed by a fenced block (```diff)", n)
		}
		var body []string
		closed := false
		for i++; i < len(lines); i++ {
			if strings.TrimRight(lines[i], " ") == "```" {
				closed = true
				break
			}
			body = append(body, lines[i])
		}
		if !closed {
			return nil, nil, fmt.Errorf("retro: patch %d has no closing ``` line", n)
		}
		patches[n] = strings.Join(body, "\n") + "\n"
	}
	return patches, rest, nil
}

// parseRetro reads a retro file (§4): a "Root cause:" line, then the
// table n | lesson | evidence | destination | file | change (a header row,
// a separator, one row a proposal; evidence ids separated by commas or
// spaces), and each row's patch block (retroPatches).
func parseRetro(text string) (root string, rows []bus.RetroRow, err error) {
	patches, lines, err := retroPatches(text)
	if err != nil {
		return "", nil, err
	}
	cols := map[string]int{}
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		if r, ok := cutFold(l, "root cause:"); ok && root == "" {
			root = strings.TrimSpace(r)
			continue
		}
		if !strings.HasPrefix(l, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(l, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if len(cols) == 0 {
			for i, c := range cells {
				cols[strings.ToLower(c)] = i
			}
			for _, need := range []string{"n", "lesson", "evidence", "destination", "file", "change", "scope"} {
				if _, ok := cols[need]; !ok {
					return "", nil, fmt.Errorf("retro: the table has no %q column (n | lesson | evidence | destination | file | change | scope [| escalate])", need)
				}
			}
			continue
		}
		if strings.Trim(strings.Join(cells, ""), "-: ") == "" { // the separator
			continue
		}
		get := func(c string) string {
			if i := cols[c]; i < len(cells) {
				return cells[i]
			}
			return ""
		}
		n, err := strconv.Atoi(get("n"))
		if err != nil {
			return "", nil, fmt.Errorf("retro: row %d: n %q is not a number", len(rows)+1, get("n"))
		}
		scope := strings.ToLower(get("scope"))
		if !slices.Contains(bus.RetroScopes, scope) {
			return "", nil, fmt.Errorf("retro: row %d: scope %q: project or general", len(rows)+1, get("scope"))
		}
		escalate := false
		if _, has := cols["escalate"]; has {
			switch v := strings.ToLower(get("escalate")); v {
			case "", "no":
			case "yes":
				escalate = true
			default:
				return "", nil, fmt.Errorf("retro: row %d: escalate %q: yes, no or empty", len(rows)+1, get("escalate"))
			}
		}
		rows = append(rows, bus.RetroRow{N: n, Lesson: get("lesson"), Evidence: strings.FieldsFunc(get("evidence"), func(r rune) bool { return r == ',' || r == ' ' }),
			Destination: strings.ToLower(get("destination")), File: strings.Trim(get("file"), "`"), Change: get("change"), Scope: scope, Escalate: escalate})
	}
	if root == "" {
		return "", nil, errors.New("retro: no \"Root cause:\" line")
	}
	for i := range rows {
		rows[i].Patch = patches[rows[i].N]
		delete(patches, rows[i].N)
	}
	for n := range patches {
		return "", nil, fmt.Errorf("retro: patch %d has no row", n)
	}
	return root, rows, nil
}

func cutFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return "", false
}

// retroPropose is agentbus retro propose <task> --file <retro.md> (§4),
// run by the retro's owner: the file parsed and checked (rows, evidence
// that exists, destinations on the base, nothing sensitive, the rejected
// list, the cap), then filed with each target's blob id and its ask opened
// or queued.
func retroPropose(ctx context.Context, d retroDeps, p retroPlusDeps, task, file string, out io.Writer) error {
	if d.Self == "" {
		return errors.New("retro propose: run it as the retro's owner (AGENT_BUS_AGENT)")
	}
	_, owner, err := d.Bus.FindRetro(ctx, task)
	if err != nil {
		return err
	}
	if owner == "" {
		return fmt.Errorf("retro propose: %s has no open retro", task)
	}
	if owner != d.Self {
		return fmt.Errorf("retro propose: %s's retro is %s's, not %s's", task, owner, d.Self)
	}
	raw, err := p.ReadFile(file)
	if err != nil {
		return fmt.Errorf("retro propose: %w", err)
	}
	root, rows, err := parseRetro(string(raw))
	if err != nil {
		return err
	}
	if len(rows) == 0 || len(rows) > bus.RetroMaxRows {
		return fmt.Errorf("retro: 1 to %d proposals, not %d", bus.RetroMaxRows, len(rows))
	}
	if health.Sensitive(root) {
		return errors.New("retro propose: the root cause matches a sensitive pattern (its value is not shown)")
	}
	var notes []string
	prune := p.Setting("retro.prune_lines")
	for i := range rows {
		row := &rows[i]
		for name, v := range map[string]string{"lesson": row.Lesson, "destination": row.Destination, "file": row.File, "change": row.Change, "evidence": strings.Join(row.Evidence, " "), "patch": row.Patch} {
			if health.Sensitive(v) {
				return fmt.Errorf("retro propose: row %d's %s matches a sensitive pattern (its value is not shown)", i+1, name)
			}
		}
		for _, id := range row.Evidence {
			ok, err := d.Bus.(retroPlusBus).EntryExists(ctx, id)
			if err != nil {
				return err
			}
			if !ok && (p.Archived == nil || !p.Archived(id)) {
				return fmt.Errorf("retro propose: row %d: evidence %s is in no stream, ledger or archive", i+1, id)
			}
		}
		if !retroDestination(row.Destination, row.File) {
			return fmt.Errorf("retro propose: row %d: %s is not a %s destination (skills/<name>/SKILL.md, roles/<name>.md, AGENTS.md, CLAUDE.md, docs/memory/lessons/<note>.md)", i+1, row.File, row.Destination)
		}
		f, err := p.Git(row.File)
		if err != nil {
			return fmt.Errorf("retro propose: row %d: %w", i+1, err)
		}
		switch {
		case row.Destination == "new skill" && f.Exists:
			return fmt.Errorf("retro propose: row %d: %s exists on the base: a new skill's file must be absent", i+1, row.File)
		case row.Destination == "new skill":
			row.Blob = bus.RetroBlobAbsent
		case !f.Exists:
			return fmt.Errorf("retro propose: row %d: %s is not on the base", i+1, row.File)
		default:
			row.Blob = f.Blob
			if prune > 0 && f.Lines > prune {
				notes = append(notes, fmt.Sprintf("%s has %d lines, past retro.prune_lines (%d): a pruning pass may be due", row.File, f.Lines, prune))
			}
		}
		// The exact text (retro-peer §4.1): one change of this file, that
		// applies to its blob on the base; the digest binds the three.
		if row.Patch == "" {
			return fmt.Errorf("retro propose: row %d: no patch: add \"Patch %d:\" and a ```diff block of the change to %s on the base", i+1, row.N, row.File)
		}
		if _, err := bus.ParseRetroPatch(row.File, row.Patch); err != nil {
			return fmt.Errorf("retro propose: row %d: %w", i+1, err)
		}
		if p.ApplyCheck == nil {
			return errors.New("retro propose: no way to check a patch against the base: refused")
		}
		if err := p.ApplyCheck(row.File, row.Patch); err != nil {
			return fmt.Errorf("retro propose: row %d: the patch does not apply to %s on the base: %w", i+1, row.File, err)
		}
		row.Digest = bus.RetroPatchDigest(row.File, row.Blob, row.Patch)
		// §7.1: the scope, read in this process; §7.2: in the template
		// source a project row stays off skills/ and roles/.
		parsed, _ := bus.ParseRetroPatch(row.File, row.Patch) // parsed above
		row.ScopeRead, row.ScopeWhy = retroScopeRead(ctx, p, row.Scope, strings.Join(parsed.Added, "\n"))
		if err := retroTemplateRule(p, *row); err != nil {
			return fmt.Errorf("retro propose: row %d: %w", i+1, err)
		}
	}
	now := p.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	rec, err := d.Bus.(retroPlusBus).RetroPropose(ctx, bus.RetroRecord{Task: task, Owner: d.Self, Root: root, Rows: rows, Notes: notes}, p.Setting("retro.max_per_day"), day.UnixMilli())
	if err != nil {
		return err
	}
	// The propose-time report (§5, §7.1): what the person's ask will say,
	// told to the proposer early. Routing to the peers is step 4.
	for _, row := range rec.Rows {
		fmt.Fprintf(out, "#%d scope %s; class: %s\n", row.N, bus.RetroScopeText(row), bus.RetroClassText(row))
	}
	name, _, _ := d.Bus.FindRetro(ctx, task)
	if rec.State == bus.RetroQueued {
		_, err = fmt.Fprintf(out, "retro %s filed, queued: another retro's ask is open; it opens when that one is routed\nnow close the request: agentbus request done %s \"proposed\"\n", task, name)
		return err
	}
	_, err = fmt.Fprintf(out, "retro %s filed, ask %s open for the person\nnow close the request: agentbus request done %s \"proposed\"\n", task, rec.AskID, name)
	return err
}

// retroShow prints the retro and each proposal's outcome (§6): routed ones
// as recorded, others as they stand; each target compared with the base
// (changed since propose, or a new skill's file now there: a conflict); a
// field matching a sensitive pattern is withheld.
func retroShow(ctx context.Context, b retroPlusBus, p retroPlusDeps, task string, out io.Writer) error {
	rec, err := b.Retro(ctx, task)
	if err != nil {
		return err
	}
	outs := rec.Outcomes
	if rec.State != bus.RetroRouted && rec.State != bus.RetroClosed {
		if outs, err = b.RetroOutcomes(ctx, task); err != nil {
			return err
		}
	}
	judged := rec // RetroAccepted reads the outcomes: the live ones before route
	judged.Outcomes = outs
	safe := func(s string) string {
		if health.Sensitive(s) {
			return "[withheld: matches a sensitive pattern]"
		}
		return s
	}
	fmt.Fprintf(out, "retro %s · %s · owner %s", task, rec.State, rec.Owner)
	if rec.AskID != "" {
		fmt.Fprintf(out, " · ask %s", rec.AskID)
	}
	if rec.PR > 0 {
		fmt.Fprintf(out, " · PR %d", rec.PR)
	}
	fmt.Fprintf(out, "\nRoot cause: %s\n", safe(rec.Root))
	for i, row := range rec.Rows {
		o := bus.RetroOutcome{N: row.N, Outcome: bus.OutcomeUnanswered}
		if i < len(outs) {
			o = outs[i]
		}
		// Accepted only while it is the text approved (retro-peer §6.4),
		// whatever the state: routed, closed, or still asked (security N1').
		var notAccepted error
		if o.Outcome == bus.OutcomeAccepted {
			if notAccepted = b.RetroAccepted(ctx, judged, row.N); notAccepted != nil {
				o.Outcome = bus.OutcomeUnverified
			}
		}
		fmt.Fprintf(out, "%d. %s", row.N, o.Outcome)
		if o.Entry != "" {
			fmt.Fprintf(out, " (%s)", o.Entry)
		}
		if notAccepted != nil {
			fmt.Fprintf(out, " · not applicable: %s", notAccepted)
		}
		fmt.Fprintf(out, " · %s · %s · %s\n   lesson: %s\n   change: %s\n   evidence: %s\n", row.Destination, safe(row.File), row.Blob, safe(row.Lesson), safe(row.Change), strings.Join(row.Evidence, ", "))
		if sc := bus.RetroScopeText(row); sc != "" {
			fmt.Fprintf(out, "   scope %s; class: %s\n", safe(sc), bus.RetroClassText(row))
		} else if row.Patch != "" {
			fmt.Fprintf(out, "   class: %s\n", bus.RetroClassText(row))
		}
		printRetroPatch(out, row, safe)
		if p.Git == nil {
			continue
		}
		f, err := p.Git(row.File)
		switch {
		case err != nil:
			fmt.Fprintf(out, "   base: unread (%v)\n", err)
		case row.Blob == bus.RetroBlobAbsent && f.Exists:
			fmt.Fprintf(out, "   conflict: %s exists on the base now\n", row.File)
		case row.Blob != bus.RetroBlobAbsent && !f.Exists:
			fmt.Fprintf(out, "   conflict: %s is gone from the base\n", row.File)
		case row.Blob != bus.RetroBlobAbsent && f.Blob != row.Blob:
			fmt.Fprintf(out, "   changed since propose (%s now): re-read the changed part before applying\n", f.Blob)
		}
	}
	for _, n := range rec.Notes {
		fmt.Fprintf(out, "note: %s\n", safe(n))
	}
	return nil
}

// printRetroPatch prints a row's digest and its exact patch, one "   | "
// line each (retro-peer §4.2: a reviewer reads the patch here). A digest
// that is not its bytes' or a patch the parser refuses is said; a row filed
// before exact patches says so.
func printRetroPatch(out io.Writer, row bus.RetroRow, safe func(string) string) {
	if row.Patch == "" {
		fmt.Fprintln(out, "   patch: none (filed before exact patches): retro apply does not apply it")
		return
	}
	fmt.Fprintf(out, "   digest: %s", row.Digest)
	if _, err := bus.ParseRetroPatch(row.File, row.Patch); err != nil {
		fmt.Fprintf(out, " · refused: %v", err)
	} else if bus.RetroPatchDigest(row.File, row.Blob, row.Patch) != row.Digest {
		fmt.Fprint(out, " · NOT the digest of this file, blob and patch: the row was rewritten")
	}
	fmt.Fprintln(out)
	for _, l := range strings.Split(strings.TrimSuffix(safe(row.Patch), "\n"), "\n") {
		fmt.Fprintf(out, "   | %s\n", l)
	}
}

// runRetroPlus is step 2's verbs; ok false when verb is not one of them.
func runRetroPlus(ctx context.Context, d retroDeps, p retroPlusDeps, verb string, args []string, out io.Writer) (bool, error) {
	b, has := d.Bus.(retroPlusBus)
	switch verb {
	case "propose", "show", "apply", "route", "withdraw", "close", "rejected", "unreject":
	default:
		return false, nil
	}
	if !has {
		return true, errors.New("retro: this bus has no retros")
	}
	if s, ok := d.Bus.(interface{ SetApprovalArchive(bus.ApprovalArchive) }); ok && p.Replies != nil {
		s.SetApprovalArchive(p.Replies)
	}
	if verb == "rejected" {
		rest, file := extractFlag(args, "--file")
		if len(rest) != 0 {
			return true, errors.New("usage: retro rejected [--file <file>]")
		}
		rows, err := b.RetroRejected(ctx, file)
		if err != nil {
			return true, err
		}
		for _, r := range rows {
			fmt.Fprintf(out, "%s · %s · from %s\n", r.File, r.Lesson, r.From)
		}
		if len(rows) == 0 {
			fmt.Fprintln(out, "no rejected proposal")
		}
		return true, nil
	}
	if verb == "unreject" { // master clears a yes with words read as a no (retro-yes-parser)
		n, err := 0, error(nil)
		if len(args) == 2 {
			n, err = strconv.Atoi(args[1])
		}
		if len(args) != 2 || !bus.ValidName(args[0]) || err != nil || n < 1 {
			return true, errors.New("usage: retro unreject <task> <n>")
		}
		if d.Self != d.Master {
			return true, fmt.Errorf("retro unreject is %s's act, not %q's", d.Master, d.Self)
		}
		if p.ProveMaster == nil {
			return true, errors.New("retro unreject: no way to prove the caller is " + d.Master + "'s process: refused")
		}
		if err := p.ProveMaster(ctx); err != nil { // AGENT_BUS_AGENT is the caller's to set
			return true, fmt.Errorf("retro unreject is %s's act: %w", d.Master, err)
		}
		if err := b.RetroUnreject(ctx, args[0], n); err != nil {
			return true, err
		}
		_, err = fmt.Fprintf(out, "retro %s #%d: no longer rejected, to confirm: the person's answer was a yes with words; a later retro may propose it again for a bare yes\n", args[0], n)
		return true, err
	}
	rest, file := extractFlag(args, "--file")
	rest, pr := extractFlag(rest, "--pr")
	if len(rest) != 1 || !bus.ValidName(rest[0]) {
		return true, fmt.Errorf("usage: retro %s <task>%s", verb, map[string]string{"propose": " --file <retro.md>", "close": " --pr <n>"}[verb])
	}
	task := rest[0]
	switch verb {
	case "propose":
		if file == "" {
			return true, errors.New("usage: retro propose <task> --file <retro.md>")
		}
		return true, retroPropose(ctx, d, p, task, file, out)
	case "show":
		return true, retroShow(ctx, b, p, task, out)
	case "apply":
		return true, retroApply(ctx, d, b, p, task, out)
	case "route", "withdraw":
		if d.Self != d.Master {
			return true, fmt.Errorf("retro %s is %s's act, not %q's", verb, d.Master, d.Self)
		}
		if verb == "withdraw" {
			if err := b.RetroWithdraw(ctx, task); err != nil {
				return true, err
			}
			_, err := fmt.Fprintf(out, "retro %s: its ask withdrawn; now agentbus retro route %s\n", task, task)
			return true, err
		}
		return true, retroRoute(ctx, b, task, out)
	case "close":
		n, err := strconv.Atoi(pr)
		if err != nil {
			return true, errors.New("usage: retro close <task> --pr <n>")
		}
		if d.Self != bus.RetroDocs { // docs applies and delivers it (spec §6, reviewer-codex on r1)
			return true, fmt.Errorf("retro close is %s's act, not %q's", bus.RetroDocs, d.Self)
		}
		if err := b.RetroClose(ctx, task, n); err != nil {
			return true, err
		}
		_, err = fmt.Fprintf(out, "retro %s closed (PR %d)\n", task, n)
		return true, err
	}
	return true, nil
}

// retroRoute is retro route, once the caller is known to be master.
func retroRoute(ctx context.Context, b retroPlusBus, task string, out io.Writer) error {
	next, err := b.RetroRoute(ctx, task)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "retro %s routed to %s (%s)\n", task, bus.RetroDocs, bus.RetroApplyName(task))
	if next != "" {
		fmt.Fprintf(out, "next retro asked: %s\n", next)
	}
	return nil
}

// gitOnBase reads file on origin/<base> in the current repository.
func gitOnBase(base string) func(file string) (gitFile, error) {
	return func(file string) (gitFile, error) {
		ref := "origin/" + base + ":" + file
		blob, err := exec.Command("git", "rev-parse", "--verify", "--quiet", ref).Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return gitFile{}, nil // absent on the base
			}
			return gitFile{}, fmt.Errorf("git: %w", err)
		}
		body, err := exec.Command("git", "show", ref).Output()
		if err != nil {
			return gitFile{}, fmt.Errorf("git show %s: %w", ref, err)
		}
		return gitFile{Blob: strings.TrimSpace(string(blob)), Lines: strings.Count(string(body), "\n"), Exists: true}, nil
	}
}

// gitApplyCheckOnBase checks a patch against origin/<base> in the current
// repository: an index of its own read from the base (GIT_INDEX_FILE), then
// git apply --cached --check. Neither the work tree nor the real index is
// touched. ParseRetroPatch ran first: the patch changes file alone.
func gitApplyCheckOnBase(base string) func(file, patch string) error {
	return func(_, patch string) error {
		dir, err := os.MkdirTemp("", "retro-index-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		env := append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
		read := exec.Command("git", "read-tree", "origin/"+base)
		read.Env = env
		if out, err := read.CombinedOutput(); err != nil {
			return fmt.Errorf("git read-tree origin/%s: %v: %s", base, err, strings.TrimSpace(string(out)))
		}
		check := exec.Command("git", "apply", "--cached", "--check", "-")
		check.Env, check.Stdin = env, strings.NewReader(patch)
		if out, err := check.CombinedOutput(); err != nil {
			return fmt.Errorf("%s", strings.TrimSpace(string(out)))
		}
		return nil
	}
}

// retroPlusFor is step 2's real dependencies for project: git on the
// project's delivery base (origin/<base>), the history archive, the
// project's settings from config.toml, the clock, the file system.
func retroPlusFor(project string, getenv func(string) string, agents agentsReader, open busarchive.Opener) retroPlusDeps {
	base, _, err := forge.ProjectDeliveryBase(getenv, project)
	if err != nil || base == "" {
		base = "dev"
	}
	return retroPlusDeps{
		Git:            gitOnBase(base),
		ApplyCheck:     gitApplyCheckOnBase(base),
		Project:        project,
		OnBase:         gitOnBaseHas(base),
		GrepBase:       gitGrepBase(base),
		ProjectAgents:  projectAgentsOf(agents, getenv),
		People:         peopleOf(getenv),
		TemplateSource: templateSourceOnBase(base),
		Repo:           gitRetroRepo(base),
		ProveMaster: func(ctx context.Context) error { // the holder's terminals, built only when asked
			return callerIsRole(ctx, realSwapDeps(os.Environ(), project), project, "master", os.Getpid())
		},
		Archived: func(id string) bool {
			ms, err := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
			if err != nil {
				return false
			}
			day := time.UnixMilli(ms)
			a, err := open(context.Background())
			if err != nil {
				return false
			}
			es, _, err := a.ReadDays(day.Add(-24*time.Hour), day.Add(24*time.Hour), 256<<20)
			if err != nil {
				return false
			}
			for _, e := range es {
				if e.ID == id {
					return true
				}
			}
			return false
		},
		Setting: func(name string) int {
			f := config.Load(config.Path(getenv), "config.toml")
			n, _ := config.ProjectValue(f, nil, project, name).Value.(int)
			return n
		},
		Now:      time.Now,
		ReadFile: os.ReadFile,
		Replies:  archivedReplies(project, open),
	}
}

// archivedReplies reads the project's history archive for the reply entries
// to an ask (ref = its id), from the day before it was asked: the approval
// checks' archive (bus.SetApprovalArchive). No archive on this host is the
// stream alone; one not ready yet is said (bus.ErrArchiveNotReady). One that
// cannot be named or read is an error, and the check approves nothing.
func archivedReplies(project string, open busarchive.Opener) bus.ApprovalArchive {
	return func(ctx context.Context, askID string) ([]bus.Event, error) {
		ms, err := strconv.ParseInt(strings.SplitN(askID, "-", 2)[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("ask id %q", askID)
		}
		a, err := open(ctx)
		if errors.Is(err, history.ErrNotReady) {
			return nil, fmt.Errorf("%w: %w", bus.ErrArchiveNotReady, err)
		}
		if err != nil {
			return nil, err
		}
		es, cut, err := a.ReadDays(time.UnixMilli(ms).Add(-24*time.Hour), time.Now().Add(24*time.Hour), 256<<20)
		if err != nil {
			return nil, err
		}
		if cut {
			return nil, errors.New("the archive is larger than one read: a reply may be missed")
		}
		var out []bus.Event
		for _, e := range es {
			if e.Stream == "cmd" && e.F["ref"] == askID {
				out = append(out, bus.ParseEntry(project+":cmd", e.ID, e.F))
			}
		}
		return out, nil
	}
}

// projectArchive opens b's project's own history archive on this host.
func projectArchive(b *bus.Bus, getenv func(string) string) busarchive.Opener {
	return busarchive.Of(b, historyDir(b.Project(), getenv))
}

// historyDir is the root of the project's history archives, "" when this
// host has no state directory.
func historyDir(project string, getenv func(string) string) string {
	if p, err := service.PathsFrom(getenv); err == nil {
		return history.Dir(p.StateDir(project))
	}
	return ""
}
