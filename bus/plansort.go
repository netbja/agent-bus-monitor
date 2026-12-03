package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

// Sorting unplanned work (plan-lifecycle §A3, Q4; step 2b): the person in
// busmon and master by the CLI attach an item to a task, add it to the next
// plan, or mark it not plan work, and undo each. Every sort is a record on
// the item in {p}:plan:unplanned: who, whether the person, when (Redis TIME)
// and why. Master never changes what the person sorted.

// PlanNextKey is {p}:plan:next: the items added to the next plan, a list of
// JSON records the release draft reads (§A4). A load keeps it: it is the
// next draft's, never the active plan's.
func PlanNextKey(project string) string { return project + ":plan:next" }

// The sorts, and their undos.
const (
	SortAttach   = "attach"   // plan attach <task> <item>: a fact on the task
	SortNext     = "next"     // plan next add <item>: appended to plan:next
	SortIgnore   = "ignore"   // plan ignore <pr>: not plan work
	SortUnattach = "unattach" // plan attach --undo <task> <item>
	SortUnnext   = "unnext"   // plan next drop <item>
	SortUnignore = "unignore" // plan ignore --undo <pr>
)

var sortActions = map[string]bool{SortAttach: true, SortNext: true, SortIgnore: true, SortUnattach: true, SortUnnext: true, SortUnignore: true}

// Sort is one sort as asked: Task only for attach and unattach; Person says
// By is the person (busmon, or the person's own CLI), else master, whose
// sort needs a Reason.
type Sort struct {
	Action string
	Item   string // req:<task> or pr:<n>
	Task   string
	By     string
	Person bool
	Reason string
}

// PlanNextItem is one item of plan:next. Times are Unix ms.
type PlanNextItem struct {
	Item   string `json:"item"`
	Title  string `json:"title,omitempty"`
	PR     int    `json:"pr,omitempty"`
	By     string `json:"by"`
	Person bool   `json:"person,omitempty"`
	At     int64  `json:"at"`
	Reason string `json:"reason,omitempty"`
}

var (
	// ErrPersonSorted: master's sort of an item the person sorted or undid.
	ErrPersonSorted = errors.New("only busmon changes it")
	// ErrSortNotDone: an undo of what was not done.
	ErrSortNotDone = errors.New("nothing to undo")
	// ErrSortNoPR: ignore of a request item that merged no PR.
	ErrSortNoPR = errors.New("it merged no PR to ignore")
)

// unplannedSort: KEYS plan, facts, ignore, next, unplanned. The person's
// mark is read from the item's entry, and from the records that outlive a
// load (the plan:next record, the task's attachment: foureyes on 4b4b4b10):
// master's act on any of them is refused. ARGV action,
// item, task, by, "1" the person, reason, the item's PR from its key ("0"
// for req:). The item's entry is read only from a hash judged for the active
// load; when listed, master's act on the person's sort is refused before any
// write, and a changed act records the sort on the entry. An item not listed
// is acted on with no record, but the person's ignore keeps its mark in the
// ignore set (<pr>:person), which PlanIgnored skips. A corrupt meta or entry refuses: who sorted it
// is unknown, never "nobody".
var unplannedSort = redis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then return redis.error_reply('PLAN_NONE') end
local plan = cjson.decode(raw)
local act, item, task = ARGV[1], ARGV[2], ARGV[3]
local person = ARGV[5] == '1'
if act == 'attach' or act == 'unattach' then
  local known = false
  for _, id in ipairs(plan.tasks) do if id == task then known = true end end
  if not known then return redis.error_reply('PLAN_TASK') end
end
local entry = nil
local m = redis.call('HGET', KEYS[5], 'meta')
if m then
  local mok, meta = pcall(cjson.decode, m)
  if not mok or type(meta) ~= 'table' then return redis.error_reply('PLAN_UNPLANNED_CORRUPT meta') end
  if meta.loaded_at == plan.loaded_at then
    local v = redis.call('HGET', KEYS[5], item)
    if v then
      local vok, e = pcall(cjson.decode, v)
      if not vok or type(e) ~= 'table' or (e.sort ~= nil and type(e.sort) ~= 'table') then
        return redis.error_reply('PLAN_UNPLANNED_CORRUPT ' .. item)
      end
      entry = e
    end
  end
end
if entry and not person and type(entry.sort) == 'table' and entry.sort.person == true then
  return redis.error_reply('PLAN_PERSON_SORTED')
end
local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
local changed = 1
if act == 'attach' or act == 'unattach' then
  local f = {}
  local old = redis.call('HGET', KEYS[2], task)
  if old then f = cjson.decode(old) end
  if type(f.attached) ~= 'table' then f.attached = {} end
  local idx = nil
  for i, a in ipairs(f.attached) do if a.item == item then idx = i end end
  if idx and not person and f.attached[idx].person == true then return redis.error_reply('PLAN_PERSON_SORTED') end
  if act == 'attach' then
    if idx then changed = 0 else
      local a = {item = item, at = now, by = ARGV[4]}
      if person then a.person = true end
      f.attached[#f.attached + 1] = a
    end
  else
    if not idx then return redis.error_reply('PLAN_NOT_DONE') end
    table.remove(f.attached, idx)
  end
  if #f.attached == 0 then f.attached = nil end
  if changed == 1 then
    f.at = now
    redis.call('HSET', KEYS[2], task, cjson.encode(f))
  end
elseif act == 'next' or act == 'unnext' then
  local found = nil
  for _, e in ipairs(redis.call('LRANGE', KEYS[4], 0, -1)) do
    local ok, d = pcall(cjson.decode, e)
    if ok and type(d) == 'table' and d.item == item then
      found = e
      if not person and d.person == true then return redis.error_reply('PLAN_PERSON_SORTED') end
    end
  end
  if act == 'next' then
    if found then changed = 0 else
      local rec = {item = item, by = ARGV[4], at = now}
      if person then rec.person = true end
      if ARGV[6] ~= '' then rec.reason = ARGV[6] end
      local pr = tonumber(ARGV[7])
      if entry then
        rec.title = entry.title
        if type(entry.pr) == 'number' and entry.pr > 0 then pr = entry.pr end
      end
      if pr > 0 then rec.pr = pr end
      redis.call('RPUSH', KEYS[4], cjson.encode(rec))
    end
  else
    if not found then return redis.error_reply('PLAN_NOT_DONE') end
    redis.call('LREM', KEYS[4], 0, found)
  end
else
  local pr = tonumber(ARGV[7])
  if pr == 0 and entry and type(entry.pr) == 'number' then pr = entry.pr end
  if pr <= 0 then return redis.error_reply('PLAN_NO_PR') end
  pr = string.format('%d', pr)
  -- The person's mark beside the PR, in the same set: it holds with no
  -- entry to carry it and goes with the set at a load (codex on 5263c3a1).
  local mark = pr .. ':person'
  if not person and redis.call('SISMEMBER', KEYS[3], mark) == 1 then
    return redis.error_reply('PLAN_PERSON_SORTED')
  end
  if act == 'ignore' then
    changed = redis.call('SADD', KEYS[3], pr)
    if person and redis.call('SADD', KEYS[3], mark) == 1 then changed = 1 end
  else
    if redis.call('SREM', KEYS[3], pr) == 0 then return redis.error_reply('PLAN_NOT_DONE') end
    redis.call('SREM', KEYS[3], mark)
  end
end
if entry and changed == 1 then
  local s = {action = act, by = ARGV[4], at = now}
  if person then s.person = true end
  if ARGV[6] ~= '' then s.reason = ARGV[6] end
  if task ~= '' then s.task = task end
  entry.sort = s
  redis.call('HSET', KEYS[5], item, cjson.encode(entry))
end
return changed`)

// SortUnplanned does one sort and records it (§A3): changed is false when
// the act was already done (attached, in the next plan, ignored), and then
// nothing is recorded. Refused before any write: an unknown action, an
// invalid item or author, a task given or missing against the action, a
// reason not one line, master's sort with no reason, a task not in the plan,
// no plan, master's on an item the person sorted (ErrPersonSorted), an undo
// of what was not done (ErrSortNotDone), and an ignore with no PR
// (ErrSortNoPR).
func (b *Bus) SortUnplanned(ctx context.Context, s Sort) (changed bool, err error) {
	if !sortActions[s.Action] {
		return false, fmt.Errorf("unknown sort %q", s.Action)
	}
	if !validAttachment(s.Item) {
		return false, fmt.Errorf("an item is req:<task> or pr:<n>, not %q", s.Item)
	}
	if !ValidName(s.By) {
		return false, fmt.Errorf("invalid author %q", s.By)
	}
	withTask := s.Action == SortAttach || s.Action == SortUnattach
	switch {
	case withTask && s.Task == "":
		return false, fmt.Errorf("%s names a task", s.Action)
	case !withTask && s.Task != "":
		return false, fmt.Errorf("%s names no task", s.Action)
	case withTask && !ValidName(s.Task):
		return false, fmt.Errorf("invalid task %q", s.Task)
	case len([]rune(s.Reason)) > PlanNoteMax || strings.ContainsAny(s.Reason, "\r\n"):
		return false, fmt.Errorf("a reason is one line of at most %d characters", PlanNoteMax)
	case !s.Person && strings.TrimSpace(s.Reason) == "":
		return false, errors.New("master's sort needs a reason (--reason)")
	}
	pr := 0
	if n, ok := strings.CutPrefix(s.Item, "pr:"); ok {
		pr, _ = strconv.Atoi(n)
	}
	person := "0"
	if s.Person {
		person = "1"
	}
	p := b.project
	n, err := unplannedSort.Run(ctx, b.r, []string{PlanKey(p), PlanFactsKey(p), PlanIgnoreKey(p), PlanNextKey(p), PlanUnplannedKey(p)},
		s.Action, s.Item, s.Task, s.By, person, s.Reason, pr).Int64()
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "PLAN_NONE"):
			return false, errors.New("no plan is loaded")
		case strings.Contains(msg, "PLAN_TASK"):
			return false, fmt.Errorf("task %q is not in the loaded plan", s.Task)
		case strings.Contains(msg, "PLAN_PERSON_SORTED"):
			return false, fmt.Errorf("the person sorted %s: %w", s.Item, ErrPersonSorted)
		case strings.Contains(msg, "PLAN_NOT_DONE"):
			return false, fmt.Errorf("%s is not %s: %w", s.Item, undoneWhat(s), ErrSortNotDone)
		case strings.Contains(msg, "PLAN_NO_PR"):
			return false, fmt.Errorf("%s: %w", s.Item, ErrSortNoPR)
		case strings.Contains(msg, "PLAN_UNPLANNED_CORRUPT"):
			return false, fmt.Errorf("plan:unplanned's %s is unreadable: its sort is unknown, nothing sorted (the next pass rewrites it)", strings.TrimSpace(msg[strings.Index(msg, "PLAN_UNPLANNED_CORRUPT")+len("PLAN_UNPLANNED_CORRUPT"):]))
		}
		return false, err
	}
	return n == 1, nil
}

func undoneWhat(s Sort) string {
	switch s.Action {
	case SortUnattach:
		return "attached to " + s.Task
	case SortUnnext:
		return "in the next plan"
	}
	return "ignored"
}

// ErrPlanNextCorrupt: a record of plan:next does not read; the list is
// unknown, never read as shorter.
var ErrPlanNextCorrupt = errors.New("plan:next holds an unreadable record")

// PlanNext reads plan:next in the order added. A corrupt record fails the
// read (ErrPlanNextCorrupt): the next draft must not lose an item unseen.
func (b *Bus) PlanNext(ctx context.Context) ([]PlanNextItem, error) {
	all, err := b.r.LRange(ctx, PlanNextKey(b.project), 0, -1).Result()
	if err != nil {
		return nil, err
	}
	var out []PlanNextItem
	for i, v := range all {
		var it PlanNextItem
		if json.Unmarshal([]byte(v), &it) != nil || !validAttachment(it.Item) {
			return nil, fmt.Errorf("%w (#%d)", ErrPlanNextCorrupt, i+1)
		}
		out = append(out, it)
	}
	return out, nil
}
