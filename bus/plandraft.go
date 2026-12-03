package bus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/redis/go-redis/v9"
)

// PlanDraftKey holds the one draft plan awaiting the person's yes
// (onboarding §8.1, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md). The
// architect writes it, so it is not master's only: the key decides
// nothing, TypedApproval does (§8.4).
func PlanDraftKey(project string) string { return project + ":plan:draft" }

// PlanDraft is {p}:plan:draft: the file and the build sheet at a commit,
// what it replaces and stops (the qid's inputs), the adoption question and
// its ask, the recorder, and the Redis TIME of the write. File and Build
// are opaque bytes, as PlanRecord.File. BuildPath is where the build sheet
// was read (plan draft's --build), so plan load rereads the same file.
type PlanDraft struct {
	Plan      string `json:"plan"`
	Path      string `json:"path"`
	Commit    string `json:"commit"`
	Blob      string `json:"blob"` // git rev-parse <commit>:<path>: plan load re-reads it (plan-lifecycle §A4)
	File      string `json:"file"`
	Build     string `json:"build"`
	BuildPath string `json:"build_path"`
	Replaces  string `json:"replaces"` // the active plan's <path>@<commit> at drafting, "" none
	Stops     string `json:"stops"`    // the in-hand tasks the draft drops, sorted, comma-joined
	QID       string `json:"qid"`
	Ask       string `json:"ask"`
	By        string `json:"by"`
	At        int64  `json:"at"`

	raw string // the record as read, for a compare-and-set
}

// StopIDs are the record's stops as a list.
func (d PlanDraft) StopIDs() []string {
	if d.Stops == "" {
		return nil
	}
	return strings.Split(d.Stops, ",")
}

// PlanDraftQID is a draft's question id (§8.1 step 4): "plan-" and 16 hex
// digits of SHA-256(path, plan, build sheet, replaces, the stopped ids
// sorted and comma-joined), NUL between each. The person's yes binds them
// all.
func PlanDraftQID(path string, file, build []byte, replaces string, stops []string) string {
	h := sha256.New()
	for i, part := range [][]byte{[]byte(path), file, build, []byte(replaces), []byte(joinSorted(stops))} {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write(part)
	}
	return "plan-" + hex.EncodeToString(h.Sum(nil))[:16]
}

func joinSorted(ids []string) string {
	s := append([]string(nil), ids...)
	sort.Strings(s)
	return strings.Join(s, ",")
}

// PlanDrafters may record a draft and ask its adoption (onboarding §8.1):
// never another agent, never the person, who approves drafts and so never
// asks. The record is writable by any agent, so the approval checks its
// recorder against this set too.
var PlanDrafters = map[string]bool{"master": true, "architect": true}

// The draft's errors.
var (
	// ErrDraftChanged: the record is not the one read (a concurrent draft,
	// a re-draft or a drop since).
	ErrDraftChanged = errors.New("the draft changed after the approval check: load again")
	// ErrNoDraft: no draft is recorded.
	ErrNoDraft = errors.New("no draft plan is recorded")
	// ErrDraftRecorded: a plain load while a draft is recorded.
	ErrDraftRecorded = errors.New("a draft plan is recorded: plan load loads only the approved draft (plan draft show)")
	// ErrActiveChanged: the active plan is not the one the draft replaces.
	ErrActiveChanged = errors.New("the active plan changed since the draft: the architect re-drafts")
	// ErrNotApproved: the person's yes does not hold in the script's re-check.
	ErrNotApproved = errors.New("the person's yes to the draft no longer holds")
	// ErrInputChanged: an input derive read for a dropped task changed
	// between part 1 and the script (§8.5); part 1, run again, derives anew.
	ErrInputChanged = errors.New("a dropped task's state changed while loading: run plan load again")
)

func draftErr(err error) error {
	if err == nil {
		return nil
	}
	for code, e := range map[string]error{"PLAN_DRAFT_CHANGED": ErrDraftChanged, "PLAN_DRAFT_RECORDED": ErrDraftRecorded,
		"PLAN_ACTIVE_CHANGED": ErrActiveChanged, "PLAN_NOT_APPROVED": ErrNotApproved, "PLAN_INPUT_CHANGED": ErrInputChanged} {
		if strings.Contains(err.Error(), code) {
			return fmt.Errorf("%w (%s)", e, code)
		}
	}
	return err
}

// PlanDraft reads the draft; ok is false when none is recorded.
func (b *Bus) PlanDraft(ctx context.Context) (PlanDraft, bool, error) {
	raw, err := b.r.Get(ctx, PlanDraftKey(b.project)).Result()
	if errors.Is(err, redis.Nil) {
		return PlanDraft{}, false, nil
	}
	if err != nil {
		return PlanDraft{}, false, err
	}
	var d PlanDraft
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return PlanDraft{}, false, fmt.Errorf("plan draft record: %w", err)
	}
	d.raw = raw
	return d, true, nil
}

// planDraftSet: KEYS draft. ARGV the record read ("" none), the new record
// (no at; "" deletes). Refuses PLAN_DRAFT_CHANGED when the record is not
// the one read.
var planDraftSet = redis.NewScript(`
local cur = redis.call('GET', KEYS[1]) or ''
if cur ~= ARGV[1] then return redis.error_reply('PLAN_DRAFT_CHANGED') end
if ARGV[2] == '' then
  redis.call('DEL', KEYS[1])
  return 1
end
local t = redis.call('TIME')
local rec = cjson.decode(ARGV[2])
rec.at = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
redis.call('SET', KEYS[1], cjson.encode(rec))
return 1`)

// SetPlanDraft records d over prev, the record its caller read (the zero
// PlanDraft: none). Any other record refuses with ErrDraftChanged (§8.1
// step 7).
func (b *Bus) SetPlanDraft(ctx context.Context, d, prev PlanDraft) error {
	d.At = 0
	rec, _ := json.Marshal(d)
	return draftErr(planDraftSet.Run(ctx, b.r, []string{PlanDraftKey(b.project)}, prev.raw, string(rec)).Err())
}

// DropPlanDraft deletes prev, the record its caller read; another refuses
// with ErrDraftChanged.
func (b *Bus) DropPlanDraft(ctx context.Context, prev PlanDraft) error {
	if prev.raw == "" {
		return ErrNoDraft
	}
	return draftErr(planDraftSet.Run(ctx, b.r, []string{PlanDraftKey(b.project)}, prev.raw, "").Err())
}

// PlanDraftApproved is §8.4's adoption check on the recorded draft: its
// qid recomputed from the bytes it stores is its qid, its ask is the
// adoption ask (adoptionAsk), and TypedApproval passes for its ask, qid and
// "yes". want is the adoption question its inputs give (plan draft builds
// it). It returns the approving entry.
func (b *Bus) PlanDraftApproved(ctx context.Context, d PlanDraft, want AskQuestion) (string, error) {
	if q := PlanDraftQID(d.Path, []byte(d.File), []byte(d.Build), d.Replaces, d.StopIDs()); q != d.QID {
		return "", fmt.Errorf("the draft's record does not hash to its qid (%s ≠ %s)", q, d.QID)
	}
	if err := b.adoptionAsk(ctx, d, want); err != nil {
		return "", err
	}
	return b.TypedApproval(ctx, d.Ask, d.QID, "yes")
}

// adoptionAsk: the record's recorder is a drafter, and its ask is kept,
// asked by that recorder, and holds want under the draft's qid (header,
// text and labels, SameQuestion). A yes to the qid in any other ask, or to
// another wording, adopts nothing (reviewer-codex on b1): the record is
// writable by any agent, the ask's author and wording are not.
func (b *Bus) adoptionAsk(ctx context.Context, d PlanDraft, want AskQuestion) error {
	if !PlanDrafters[d.By] {
		return fmt.Errorf("the draft was recorded by %q, who may not draft", d.By)
	}
	def, err := b.askDef(ctx, d.Ask)
	if errors.Is(err, ErrAskRefused) {
		return fmt.Errorf("the adoption ask %s is no longer kept: the draft must be asked again (plan draft)", d.Ask)
	}
	if err != nil {
		return err
	}
	if def.From != d.By {
		return fmt.Errorf("ask %s is %s's, not the draft's recorder %s", d.Ask, def.From, d.By)
	}
	for _, q := range def.Questions {
		if q.ID == d.QID && want.ID == d.QID && SameQuestion(q, want) {
			return nil
		}
	}
	return fmt.Errorf("ask %s does not hold the adoption question of this draft (%s)", d.Ask, d.QID)
}

// afterDraftCheck runs between LoadPlanDraft's two parts (a test's race).
var afterDraftCheck func()

// LoadPlanDraft loads the recorded draft (§8.5): file and build are the
// bytes read from Git at commit, want the adoption question they give for
// a qid, inputs the raw values derive read for the tasks the draft drops
// while not in hand (ReadDraftInputs, read before the caller derived).
// Part 1, here, recomputes the qid from them, the active plan and the
// record's stops, and checks the person's yes (TypedApproval, with the
// archive when one is set). Part 2, planLoadDraft, re-checks what the
// broker holds, inputs included, and only then sets the plan, keeping the
// facts of tasks still in it and deleting the ignore set and the draft. It
// returns the approving entry, kept as PlanRecord.Approved.
func (b *Bus) LoadPlanDraft(ctx context.Context, path, commit string, file, build []byte, tasks []string, want func(qid string) AskQuestion, inputs []DraftInput) (string, error) {
	d, ok, err := b.PlanDraft(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrNoDraft
	}
	replaces := ""
	if rec, ok, err := b.Plan(ctx); err != nil {
		return "", err
	} else if ok {
		replaces = rec.Path + "@" + rec.Commit
	}
	if q := PlanDraftQID(path, file, build, replaces, d.StopIDs()); q != d.QID {
		return "", fmt.Errorf("this file is not the draft the person approved (qid %s ≠ %s)", q, d.QID)
	}
	q := want(d.QID)
	if err := b.adoptionAsk(ctx, d, q); err != nil {
		return "", fmt.Errorf("a draft awaits the person's yes: %w", err)
	}
	entry, err := b.TypedApproval(ctx, d.Ask, d.QID, "yes")
	if err != nil {
		return "", fmt.Errorf("a draft awaits the person's yes: %w", err)
	}
	if afterDraftCheck != nil {
		afterDraftCheck()
	}
	return entry, b.runPlanLoadDraft(ctx, draftLoadArgs{qid: d.QID, ask: d.Ask, path: path, commit: commit,
		file: string(file), build: string(build), entry: entry, tasks: tasks, question: q, inputs: inputs})
}

type draftLoadArgs struct {
	qid, ask, path, commit, file, build, entry string
	tasks                                      []string
	question                                   AskQuestion  // the adoption question, as adoptionAsk checks it
	inputs                                     []DraftInput // as read in part 1
}

// luaHashDigest is HashDigest in Lua: the fields sorted byte by byte (Lua's
// < uses strcoll, and Redis sets LC_COLLATE from its environment).
const luaHashDigest = `
local function bless(a, b)
  for k = 1, math.min(#a, #b) do
    local x, y = string.byte(a, k), string.byte(b, k)
    if x ~= y then return x < y end
  end
  return #a < #b
end
local function hashdigest(key)
  local kv = redis.call('HGETALL', key)
  local fields, vals = {}, {}
  for i = 1, #kv, 2 do table.insert(fields, kv[i]); vals[kv[i]] = kv[i + 1] end
  table.sort(fields, bless)
  local parts = {}
  for _, f in ipairs(fields) do table.insert(parts, f .. '\0' .. vals[f] .. '\0') end
  return redis.sha1hex(table.concat(parts))
end
`

// planLoadDraft: KEYS plan, facts, ignore, draft, asks, cmd, then one per
// input. ARGV qid, ask, path, file, build, entry, the new plan record (no
// loaded_at), the adoption question's header, text and labels
// (newline-joined), the drafters (PlanDrafters, comma-joined), then per
// input its kind, field, "1" present or "0" absent, and value. The ask's
// record must be kept, asked by the draft's recorder, a drafter, and hold
// that question (adoptionAsk, again); every input must be as read.
var planLoadDraft = redis.NewScript(luaHashDigest + `
local raw = redis.call('GET', KEYS[4])
if not raw then return redis.error_reply('PLAN_DRAFT_CHANGED') end
local d = cjson.decode(raw)
if d.qid ~= ARGV[1] or d.ask ~= ARGV[2] or d.path ~= ARGV[3] or d.file ~= ARGV[4] or d.build ~= ARGV[5] then
  return redis.error_reply('PLAN_DRAFT_CHANGED')
end
local active = ''
local cur = redis.call('GET', KEYS[1])
if cur then
  local c = cjson.decode(cur)
  active = c.path .. '@' .. c.commit
end
if active ~= (d.replaces or '') then return redis.error_reply('PLAN_ACTIVE_CHANGED') end
local drafter = false
for x in string.gmatch(ARGV[11], '[^,]+') do if x == d.by then drafter = true end end
if not drafter then return redis.error_reply('PLAN_NOT_APPROVED') end
local def = redis.call('HGET', KEYS[5], ARGV[2])
if not def then return redis.error_reply('PLAN_NOT_APPROVED') end
def = cjson.decode(def)
if def.from ~= d.by then return redis.error_reply('PLAN_NOT_APPROVED') end
local asked = false
for _, q in ipairs(def.questions or {}) do
  if q.id == ARGV[1] then
    local labels = {}
    for _, o in ipairs(q.options or {}) do table.insert(labels, o.label) end
    asked = q.header == ARGV[8] and q.question == ARGV[9] and table.concat(labels, '\n') == ARGV[10]
  end
end
if not asked then return redis.error_reply('PLAN_NOT_APPROVED') end
local a = redis.call('HGET', KEYS[5], ARGV[2] .. '|a|' .. ARGV[1])
if not a then return redis.error_reply('PLAN_NOT_APPROVED') end
a = cjson.decode(a)
if a.choice ~= 'yes' or a.withdrawn == true or a.by == d.by then return redis.error_reply('PLAN_NOT_APPROVED') end
local es = redis.call('XRANGE', KEYS[6], ARGV[6], ARGV[6])
if #es > 0 then
  local f = {}
  local kv = es[1][2]
  for i = 1, #kv, 2 do f[kv[i]] = kv[i + 1] end
  if f.type ~= 'reply' or f.ref ~= ARGV[2] or f.qid ~= ARGV[1] or f.typed ~= 'yes' or f.said ~= 'yes' then
    return redis.error_reply('PLAN_NOT_APPROVED')
  end
end
for i = 8, #KEYS do
  local j = 12 + (i - 8) * 4
  local kind, field, present, want = ARGV[j], ARGV[j + 1], ARGV[j + 2], ARGV[j + 3]
  local got, has = '', '1'
  if kind == 'field' then
    local v = redis.call('HGET', KEYS[i], field)
    if v then got = v else has = '0' end
  elseif kind == 'digest' then
    got = hashdigest(KEYS[i])
  elseif kind == 'last' then
    local e = redis.call('XREVRANGE', KEYS[i], '+', '-', 'COUNT', 1)
    if #e > 0 then got = e[1][1] end
  else
    return redis.error_reply('PLAN_INPUT_KIND ' .. tostring(kind))
  end
  if has ~= present or got ~= want then return redis.error_reply('PLAN_INPUT_CHANGED') end
end
local t = redis.call('TIME')
local rec = cjson.decode(ARGV[7])
rec.loaded_at = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local keep = {}
for _, id in ipairs(rec.tasks) do keep[id] = true end
for _, f in ipairs(redis.call('HKEYS', KEYS[2])) do
  if not keep[f] then redis.call('HDEL', KEYS[2], f) end
end
redis.call('SET', KEYS[1], cjson.encode(rec))
redis.call('DEL', KEYS[3], KEYS[4], KEYS[7])
return 1`)

func (b *Bus) runPlanLoadDraft(ctx context.Context, a draftLoadArgs) error {
	rec, _ := json.Marshal(PlanRecord{Path: a.path, Commit: a.commit, Tasks: a.tasks, File: a.file, Approved: a.entry})
	p := b.project
	keys := []string{PlanKey(p), PlanFactsKey(p), PlanIgnoreKey(p), PlanDraftKey(p), AsksKey(p), StreamKey(p, "cmd"), PlanUnplannedKey(p)}
	args := []any{a.qid, a.ask, a.path, a.file, a.build, a.entry, string(rec), a.question.Header, a.question.Question, optionLabels(a.question), drafterList()}
	for _, x := range a.inputs {
		if !ownKey(p, x.Key) {
			return fmt.Errorf("draft input %q is not a key of %s", x.Key, p)
		}
		present := "0"
		if x.Present {
			present = "1"
		}
		keys = append(keys, x.Key)
		args = append(args, x.Kind, x.Field, present, x.Value)
	}
	return draftErr(planLoadDraft.Run(ctx, b.r, keys, args...).Err())
}

func drafterList() string {
	l := make([]string, 0, len(PlanDrafters))
	for a := range PlanDrafters {
		l = append(l, a)
	}
	return strings.Join(l, ",")
}

func optionLabels(q AskQuestion) string {
	l := make([]string, len(q.Options))
	for i, o := range q.Options {
		l[i] = o.Label
	}
	return strings.Join(l, "\n")
}
