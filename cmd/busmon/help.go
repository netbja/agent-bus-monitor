package main

import (
	"strings"
)

// helpText is the legend (F1): KEYS generated from the key tables, then every
// state, flag, type and counter on the screen, in words. The panels stay
// compact precisely because this exists.
func helpText() []Line {
	var b body
	head := func(s string) { b.seg(RoleAccent, s).text("\n") }
	row := func(k, v string) { b.text("  ").text(Fit(k, 20)).text(" " + v + "\n") }
	more := func(v string) { b.text("  " + Fit("", 20) + " " + v + "\n") }
	blank := func() { b.text("\n") }
	sub := func(s string) { b.text("  ").seg(RoleMuted, s).text("\n") }

	head("KEYS")
	for _, sec := range []struct {
		name string
		m    Mode
	}{{"panels", ModePanel}, {"writing a message", ModeInput}, {"editing the filter", ModeFilter}, {"an open detail", ModeOverlay}, {"answering questions", ModeAsk}, {"the settings page (C)", ModeSettings}, {"the projects page (M)", ModeProjects}, {"a project's delete (d on M)", ModeProjectDelete}, {"the cleanup table (/cleanup)", ModeCleanup}, {"the notifications setup", ModeNotifySetup}, {"the compose window", ModeCompose}, {"the compose window's file list (@ in the text)", ModeComposeFile}, {"the chat's history (a message selected)", ModeChatHistory}, {"the chat's decision (an ask's card)", ModeChatDecision}, {"the chat's agent selector (Ctrl+A)", ModeChatPick}, {"the first-launch tour", ModeTour}, {"the project picker (--new)", ModePick}} {
		sub(sec.name)
		for _, bd := range bindings(sec.m) {
			if k, d, ok := helpRow(bd); ok {
				row(k, d)
			}
		}
	}
	row("1 2 3 (4)", "medium and narrow screens: switch the visible panel")
	row("click / wheel", "click selects, click on the selected row opens it; the wheel scrolls")
	more("a click outside an open detail closes it, like esc")
	row("click on a card", "Board: selects it, on the selected card opens its window; on its "+GlyphGate+" prompt opens the agent's terminal, on its "+GlyphGate+" ask or "+GlyphGate+" merge the card's window, on its "+GlyphGate+" answer the chat at it")
	row(GlyphCardFocus+" WRITE", "the chat's input with the keyboard, the cursor in it; a "+GlyphChatBarOn+" bar beside a message: the messages have it, that one selected.")
	more("tab goes from one to the other. No mark: the page has the keyboard")
	row("sender not verified", "in the chat's header, an agent's message selected: a bus name is not bound to who wrote the entry.")
	row("<your name>?", notFromHere+": an entry in your name that an agent may have written, or you from another machine.")
	more("busmon knows the newest 500 entries it sent, its merge yeses and answers since v0.38 only: an older one reads the same.")
	row(GlyphSaidHere+" "+GlyphSaidYou+" at a row's end", "in the chat: "+GlyphSaidHere+" busmon's own words, "+GlyphSaidYou+" yours where they have no background; nobody else's text reaches that cell.")
	row("i : @", "write: @agent text wakes that agent, @all text every agent; plain text is a broadcast nobody reads (Enter twice)")
	row(GlyphUp+" vX.Y.Z", "header: a newer release exists - run ./setup.sh update (checked once a day; AGENT_BUS_NO_UPDATE_CHECK=1 turns it off)")
	row("lsp go", "header: the code-intel servers, by language: green ready, amber starting or indexing, red an error, dim none running;")
	more("without colours go:ok, go:idx, go:err, go:idle; the pointer on it, or a click, says which server")
	row(themeIcon(iconMode, "light")+" "+themeIcon(iconMode, "dark"), "header: the theme on screen, light or dark; a click switches to the other and saves it, as /theme (C sets auto again)")
	blank()

	// The palette's own table (palette spec §4.1, §8.1): / or Ctrl+P.
	head("COMMANDS")
	sub("/ or Ctrl+P on the panels and pages, or / at the start of the line (i or :); Tab completes, Enter runs, // sends a /")
	usageW := 0 // the longest usage, so none is cut (/self-repair reset <agent>)
	for _, c := range paletteTable {
		usageW = max(usageW, Width(paletteUsage(c)))
	}
	cmdRow := func(k, v string) { b.text("  ").text(Fit(k, usageW)).text(" " + v + "\n") }
	for _, c := range paletteTable {
		desc := c.Summary
		if key := paletteKeyHint(c, false); key != "" {
			desc += " (" + key + ")"
		}
		if len(c.Aliases) > 0 {
			desc += "; also /" + strings.Join(c.Aliases, ", /")
		}
		cmdRow(paletteUsage(c), desc)
	}
	blank()

	head("STATES")
	row(GlyphWorking+" working", "the state the agent DECLARED the last time it published a status.")
	row(GlyphIdle+" idle", "Silence never changes it: an agent that said working and went quiet")
	row(GlyphBlocked+" blocked", "still reads working. Any other recorded value is shown as written.")
	row(GlyphDone+" done", "")
	row(GlyphNone+" no state declared", "seen on the bus (a report, a lease) but it never published a state.")
	row("updated", "bar and age of that declaration: the bar empties over 10 minutes.")
	more("It measures freshness, not liveness - the bus has no heartbeat.")
	row("ctx", "the context fill: a bar, amber from the alert, red at the urgent fill, and its percent;")
	more("without a fresh fill, the raw tokens its client gave.")
	row("mem cpu", "its terminal's processes: resident memory and CPU (180% is 1.8 cores),")
	more("as the dispatcher last saw them; mem is amber at limits.warn_at of its share of")
	more("the holder's cap. Wide screens only; the detail names the largest.")
	row("sort", "attention first: escalated, gated or blocked; then queued or being woken;")
	more("then working, idle, other states, done, no state declared. Names inside each.")
	blank()
	sub("flags")
	row("prompt", "its own client asks something in its tab (a limit menu, a permission): it reads waiting; answer it in that tab.")
	row("swapping", "agentbus swap is replacing it by its role on another profile: the dispatcher leaves its pane alone.")
	row("reloading", "agentbus reload is restarting it on the same role and profile, resumed: the dispatcher leaves its pane alone.")
	row("retiring", "agentbus retire --forget is ending this pop: its pane closes, then it is unregistered.")
	row("self-repair", "the dispatcher is relaunching this dead agent in a new pane, resumed (self-repair).")
	row("done Nm", "a pop the dispatcher judged finished N minutes ago: master was told to end it (retire --forget).")
	row("handoff", "it declared a hand-off (agentbus handoff) and has not moved on since: a fresh session can resume from its report.")
	row("escalated", "the dispatcher could not wake this agent and told the escalation target.")
	row("escalating", "that escalation is being published.")
	row("gate N", "N open 4-eyes challenges gate this agent: it must wait for a verdict.")
	row("deferred", "a wake is due but the pane was not ready (busy, focused, typed input).")
	row("unobserved", "a wake line was typed but its nonce was never seen on screen.")
	row("waking", "the dispatcher reserved a wake and is typing the line.")
	row("woken", "the nonce was echoed on the agent's screen - not proof it read or accepted anything.")
	row("busy", "the dispatcher saw the pane running a turn while the agent does not declare working (observed, not declared).")
	row("idle?", "the agent reads working, but the dispatcher has seen its pane ready for a while (display.idle_hint_after; a hint).")
	row("update", "a newer client is installed than this agent runs: sentinel proposes a reload (/exit, then agentbus up --resume).")
	row("pilot", "holds the pilot lease (the master).")
	row("armed", "a receiver lease is live: something subscribes for this agent. A lease, not a state.")
	row("stale N", "N addressed entries older than the 24h horizon; they wake no one.")
	row("bgN  bg?", "the last flag, in its own slot: N background tasks its hooks counted; bg? when the count is unknown (declared work, processes seen, or a failed read); "+GlyphClock+" a scheduled wakeup. Dim, amber once the oldest is older than display.bg_warn_after. The tasks are on its page.")
	row("wake:<value>", "a wake state this busmon does not know, shown as stored.")
	blank()
	sub("activity types")
	row("status", "a state declaration (state - message).")
	row("report  auto", "an agent's report; auto = written by a hook. (+N): more text retained.")
	row("notify", "a broadcast note; nobody reads it and nothing wakes for it.")
	row("request", "a directive carrying a tracked request (agentbus request send).")
	row("directive  reply", "a cmd to an agent, and its answer.")
	row("challenge  verdict", "4-eyes: a review request and its decision.")
	row("escalation", "the dispatcher could not wake an agent.")
	row("resolved", "the dispatcher says an escalation is over; Now no longer shows it.")
	row("blocked", "a request target reports it cannot proceed.")
	row("complete", "the conductor integrated every mission of a change revision.")
	row("board", "task, owner, state and age; working, requested, accepted, blocked, done.")
	blank()

	head("DELIVERY")
	sub("the state line, the header's second: " + signFine + " fine, " + signProblem + " look at it, " + signUnknown + " not measured, " + signOff + " off or not started")
	row("Bus", "busmon's OWN link to Redis. "+signProblem+" Bus down Ns: busmon is blind,")
	more("the agents may be fine; values on screen are the last ones read.")
	row("F5 health", "measured project checks; unknown counts as unhealthy, and remediation is guidance only.")
	row("F6 ideas", "the project's ideas by state (to discuss, decided, doing, later, dropped); y l d x set one at once, s picks, u undoes, the person only; Y copies an idea.")
	row("Dispatcher", "it holds the lease: unarmed agents are woken in their panes.")
	more("down or stopped: nothing wakes an unarmed agent, and Health reads ?, for the dispatcher measures it.")
	row("Missions", "the conductor runs, armed; down: a change is loaded but no conductor runs (its work is stalled); disarmed; tests n/m while a change's missions run.")
	row("back HH:MM", "on a quota: the dispatcher holds this provider's agents until then.")
	sub("the services' icons, beside the names (display.icons: nerd, else agent-font's plain ones); the first thing to go for room")
	row(nfBus+" "+GlyphSvcBus+" bus", "busmon's own link to Redis, as above.")
	row(nfHeartPulse+" "+GlyphSvcHealth+" health", "the F5 checks: N to do, ? not measured yet.")
	row(nfCallSplit+" "+GlyphSvcDispatch+" dispatch", "down, failed, gave up, waiting for the holder: the service that wakes agents.")
	row(nfCalendarClk+" "+GlyphSvcMissions+" missions", "the conductor, as above.")
	more("rest the pointer on a service, or click it: a label says what it is and its state; a click on health opens F5 too.")
	more("the same on a gauge's provider icon (its quota's state) and on an agent's flags cell (what each flag means).")
	row("used", "account windows consumed per provider (session / week), shared by every agent.")
	row("queue", "messages that would wake this agent: addressed, not wake=no, within the horizon.")
	more(GlyphNone + " = measured zero, " + GlyphDash + " = not measured yet, N? = last read failed.")
	row("lag (detail)", "entries in the SHARED cmd stream this agent's group has not read: not a work queue.")
	row("gap (detail)", "entries may have been trimmed before this agent read them - possible, not proven.")
	blank()
	sub("requests")
	row("requested", "published and recorded; nobody has accepted it.")
	row("accepted", "the target explicitly accepted it.")
	row("written to output", "the bytes reached a subscriber's output - not proof the agent read them.")
	row("queued", "no delivery attempt is recorded - not proof none happened.")
	row("no deadline set", "the request carries no expiry; busmon never invents one.")
	row("body not retained", "the request text reads back empty; trimmed, deleted and never-existed look alike.")
	row("untracked threads", "cmd threads with no answer in the retained history; never shown as accepted.")
	blank()
	sub("message text")
	row("full text retained", "the whole text is stored and shown.")
	row("truncated at publish", "MARKED as cut when published; the rest was never stored. A trailing "+GlyphEllipsis+" proves nothing.")
	row("one-line preview", "nothing beyond the preview is stored for this entry.")
	row("completeness not marked", "published before the marker existed; busmon cannot promise it is whole.")
	row("not retained", "the entry reads back empty; the cause is unknown.")
	return b.Lines()
}

func helpTitle() string { return "Help" }

// helpRow is a binding's KEYS line: its keys with the help-only alternates,
// and its footer hint or, failing that, its help text. A binding with neither
// is folded into another row (j under the arrows, 2-4 under "1 2 3 (4)").
func helpRow(b binding) (keys, desc string, ok bool) {
	desc = b.Help // the help's own words when a binding has them; the footer keeps the short hint
	if desc == "" {
		desc = b.Hint
	}
	if desc == "" {
		return "", "", false
	}
	keys = b.Keys
	if b.Alt != "" {
		keys += " " + b.Alt
	}
	return keys, desc, true
}
