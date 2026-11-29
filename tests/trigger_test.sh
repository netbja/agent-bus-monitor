#!/usr/bin/env bash
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$DIR/.." && pwd)"
source "$DIR/lib.sh"
T="$REPO/scripts/daily-review-trigger.sh"
B="$REPO/scripts/bootstrap"

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
stub="$tmp/bin"

# The trigger prepends $HOME/.local/bin to PATH (cron's minimal env), so a real agentbus
# installed on this machine would shadow a plain PATH-stub. Point HOME at a temp dir and stub
# inside its .local/bin so the stub wins regardless of what's really installed.
home="$tmp/home"; localbin="$home/.local/bin"; mkdir -p "$localbin"

# (a) dry-run prints the directive when the sentinel is up.
make_stub "$localbin" agentbus 0 "w3:p2"    # `agentbus pane sentinel` -> w3:p2
out="$(HOME="$home" AGENT_BUS_PROJECT=demo DAILY_REVIEW_DRYRUN=1 "$T")"
assert_contains "$out" "would send: agentbus --project demo cmd sentinel" "trigger names the directive"
assert_contains "$out" "agent-bus-sentinel skill"   "trigger message references the skill"

# (b) sentinel up: the review is a bus directive to sentinel (the dispatcher wakes it); herdr is
# never called (herdr exit).
rm -f "$localbin/agentbus.calls"
make_stub "$localbin" herdr 0
HOME="$home" AGENT_BUS_PROJECT=demo "$T"
assert_contains "$(cat "$localbin/agentbus.calls")" "--project demo cmd sentinel [cron review]" "the review is sent to sentinel on the bus"
assert_eq "$([[ -f "$localbin/herdr.calls" ]] && echo called || echo never)" "never" "herdr never called"

# (c0) sentinel down -> skip, exit 0, nothing sent.
make_stub "$localbin" agentbus 1            # pane lookup fails
rm -f "$localbin/agentbus.calls"
assert_exit 0 "skips cleanly when sentinel down" -- bash -c "HOME='$home' AGENT_BUS_PROJECT=demo '$T'"
assert_eq "$(grep -c ' cmd ' "$localbin/agentbus.calls")" "0" "nothing sent when sentinel down"

# (c) crontab install is idempotent.
make_stub "$stub" docker 0
cronfile="$tmp/cron.txt"; : > "$cronfile"
cat > "$stub/crontab" <<EOF
#!/usr/bin/env bash
if [[ "\${1:-}" == "-l" ]]; then cat "$cronfile"; else cat > "$cronfile"; fi
EOF
chmod +x "$stub/crontab"
export SKILLS_DEST="$tmp/skills" POCOCK_SKILLS_ROOT="$tmp/pocock" REPO_SKILLS="$tmp/reposkills"
for s in tdd implement code-review diagnosing-bugs codebase-design domain-modeling to-spec wayfinder to-tickets; do mkdir -p "$tmp/pocock/engineering/$s"; echo x >"$tmp/pocock/engineering/$s/SKILL.md"; done
for s in agent-bus agent-bus-master agent-bus-sentinel agent-bus-security agent-bus-docs agent-bus-onboard; do mkdir -p "$tmp/reposkills/$s"; echo x >"$tmp/reposkills/$s/SKILL.md"; done
run_cron() { PATH="$stub:$PATH" AGENTBUS_PROJECTS_DIR="$tmp/projects" "$B" new demo --cron >/dev/null; }
run_cron; run_cron
assert_eq "$(grep -c 'daily-review: demo' "$cronfile")" "1" "cron line installed exactly once"
assert_eq "$(grep -c 'HERDR' "$cronfile")" "0" "the cron line carries no herdr session"

# (d) prefix collision: "dem" is a substring of "demo" — whole-line tag match must still install it
#     (regression guard for grep -qxF vs -qF).
PATH="$stub:$PATH" AGENTBUS_PROJECTS_DIR="$tmp/projects" "$B" new dem --cron >/dev/null
assert_eq "$(grep -c 'daily-review: dem$' "$cronfile")"  "1" "prefix project 'dem' installs despite 'demo' present"
assert_eq "$(grep -c 'daily-review: demo$' "$cronfile")" "1" "'demo' cron still present after 'dem' install"
finish
