package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

type busmonSettings struct {
	ConfirmQuit bool // q asks first (display.confirm_quit)
	PopupAfter  time.Duration
	Snooze      time.Duration
	Bell        bool
	Fade        bool
	Animations  bool // the Board's motion (display.animations, board-plan-refinements §8)
	Theme       string
	Limit       int
	Identity    string
	UpdateCheck bool
	IdleHint    time.Duration // display.idle_hint_after (auto-state; 0 = off)
	BgWarn      time.Duration // display.bg_warn_after: the bgN badge in the warning colour (agents-bg-flags; 0 = never)
	StuckAfter  time.Duration // dispatch.stuck_after (agent-screen-blocked §3; 0 = off)
	IdleView    time.Duration // display.idle_view_after: the idle view after this long without input (0 = off)
	// FollowResume is display.follow_resume_after: Activity back to
	// auto-scroll after this long without input (0 = off; follow-resume).
	FollowResume time.Duration
	// board.no_accept_after and no_reply_after: the Board's alerts on a late
	// tracked request (views-redesign §3; 0 = off)
	NoAcceptAfter, NoReplyAfter time.Duration
	WipLimit                    int           // board.wip_limit for the shown project (wip-limit §3.5; 0 = none), read by newShell
	Icons                       string        // display.icons: off, nerd or agent-font (busmon-icons)
	Rendering                   finedraw.Mode // display.rendering resolved (display.graphs mapped; tui-rendering §3)
	RenderingBy                 string        // what decided it (finedraw.By*), for the settings page
	AtPath                      string        // compose.at_path: absolute or relative (compose-at-file §5)
	ContextKey                  string        // compose.context_key: the chip's key (status-summary §4.1)
	EnterSends                  bool          // input.enter_sends: Enter sends in the compose window (board-plan-k K4); the zero value, off, is the old Enter (a new line)
	DateFormat                  string        // display.date_format: relative, iso or clock12 (quota settings §2.3)
	NoFollow                    bool          // display.follow off: Activity never scrolls by itself (palette spec §8.3); the zero value is the default, on
	// projects.delete_files and delete_backups: what a delete also removes
	// from disk (projects-admin §5.5)
	DeleteFiles, DeleteBackups bool
	Dev                        bool // dev: development mode, shown in the header (self-repair 4.5)
	Sound                      soundSettings
	Note                       string
	StallAfter                 time.Duration // board.stall_after: the diagnosis's stall, no progress this long (board-plan-refinements §5.1; 0 off)

	// chat.* (chat-ui-v2-plan §10): the chat pane's width in percent of the
	// screen, its times (clock, relative or off), the person's message
	// backgrounds, and how many days back a thread is read on open
	ChatWidth, ChatHistoryDays int
	ChatTimestamps             string
	ChatBackgrounds            bool
	// person.name as set, the name on the person's chat messages (C2,
	// chat-ui-v2-plan §5); "" draws "you". Not Identity, which --as and
	// identity.as override.
	PersonName string
	// ProposeTeamStart is busmon.propose_team_start (team-start-proposal).
	ProposeTeamStart bool
}

// soundSettings are the sound.* keys (busmon-sounds), as sound.go plays them.
type soundSettings struct {
	Mode   string            // player, bell or off; "" = unset (the legacy waiting.bell decides)
	Volume int               // 0..100
	Events []string          // the events that sound
	Quiet  string            // HH:MM-HH:MM, sound.quiet else notify.quiet; "" = none
	Files  map[string]string // sound.file.<event>, as written
}

// loadSoundSettings reads the sound.* keys through r.
func loadSoundSettings(r config.Resolver) soundSettings {
	s := soundSettings{Volume: r.Int("sound.volume"), Quiet: r.String("sound.quiet"), Files: map[string]string{}}
	if m := r.Get("sound.mode"); m.Source != "default" && !m.Invalid {
		s.Mode = m.Value.(string)
	}
	for _, e := range strings.Split(r.String("sound.events"), ",") {
		if e = strings.TrimSpace(e); e != "" {
			s.Events = append(s.Events, e)
		}
	}
	if s.Quiet == "" {
		s.Quiet = r.String("notify.quiet")
	}
	for _, e := range config.RaisedSoundEvents {
		s.Files[e] = r.String("sound.file." + e)
	}
	return s
}

// settingsFlags are busmon's flags over the settings: they win over every
// other source. An empty Theme or As is not given.
type settingsFlags struct {
	LimitSet bool
	Limit    int
	Theme    string
	As       string
}

// loadBusmonSettings resolves busmon's settings through the registry (spec
// docs/superpowers/specs/2026-10-29-config-file-design.md): flag, env,
// config.toml, busmon.toml (legacy), default, per key. A file problem is a
// note, never a failure. An invalid env theme or name keeps its raw value, so
// the validation after this stops busmon as it always has.
func loadBusmonSettings(getenv func(string) string, flags settingsFlags) busmonSettings {
	cfg := config.Load(config.Path(getenv), "config.toml")
	legacy := config.LoadLegacy(config.LegacyPath(getenv), "busmon.toml")
	r := config.Resolver{Getenv: getenv, Files: []*config.File{cfg, legacy}}
	s := busmonSettings{
		PopupAfter: r.Duration("waiting.popup_after"), Snooze: r.Duration("waiting.snooze"),
		Bell: r.Bool("waiting.bell"), Fade: r.Bool("waiting.fade"),
		Limit: r.Int("display.limit"), UpdateCheck: r.Bool("updates.check"), IdleHint: r.Duration("display.idle_hint_after"), BgWarn: r.Duration("display.bg_warn_after"), StuckAfter: r.Duration("dispatch.stuck_after"),
		IdleView:      r.Duration("display.idle_view_after"),
		FollowResume:  r.Duration("display.follow_resume_after"),
		NoAcceptAfter: r.Duration("board.no_accept_after"), NoReplyAfter: r.Duration("board.no_reply_after"), StallAfter: r.Duration("board.stall_after"),
		Icons:       r.String("display.icons"),
		AtPath:      r.String("compose.at_path"),
		ContextKey:  r.String("compose.context_key"),
		EnterSends:  r.Bool("input.enter_sends"),
		DateFormat:  r.String("display.date_format"),
		NoFollow:    !r.Bool("display.follow"),
		Animations:  r.Bool("display.animations"),
		ConfirmQuit: r.Bool("display.confirm_quit"),
		DeleteFiles: r.Bool("projects.delete_files"), DeleteBackups: r.Bool("projects.delete_backups"),
		Dev: r.Bool("dev"),
	}
	s.ChatWidth, s.ChatTimestamps = r.Int("chat.width"), r.String("chat.timestamps")
	s.ChatBackgrounds, s.ChatHistoryDays = r.Bool("chat.backgrounds"), r.Int("chat.history_days")
	s.PersonName = r.String("person.name")
	s.ProposeTeamStart = r.Bool("busmon.propose_team_start")
	s.Rendering, s.RenderingBy = resolveRendering(r, getenv)
	s.Sound = loadSoundSettings(r)
	raw := func(name string) string { k, _ := config.Lookup(name); return getenv(k.Env) }
	if t := r.Get("display.theme"); t.Invalid {
		s.Theme = raw("display.theme")
	} else {
		s.Theme = t.Value.(string)
	}
	if as := r.Get("identity.as"); as.Invalid {
		s.Identity = raw("identity.as")
	} else {
		s.Identity = as.Value.(string)
	}
	if s.Identity == "" { // the person's own name, before "pilot" (busmon-cli-flags item 3); an invalid one resolves to its default, ""
		s.Identity = r.String("person.name")
	}
	if flags.LimitSet {
		s.Limit = flags.Limit
	}
	if flags.Theme != "" {
		s.Theme = flags.Theme
	}
	if flags.As != "" {
		s.Identity = flags.As
	}
	var notes []string
	for _, f := range []*config.File{cfg, legacy} {
		for _, w := range f.Warnings {
			notes = append(notes, w.String())
		}
	}
	s.Note = strings.Join(notes, "; ")
	return s
}

func oneOf(s string, options ...string) bool {
	for _, option := range options {
		if s == option {
			return true
		}
	}
	return false
}

func ifSet(set bool, value string) string {
	if set {
		return value
	}
	return ""
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "; " + b
}

func (s busmonSettings) validateIdentity() error {
	if s.Identity != "" && !bus.ValidName(s.Identity) {
		return fmt.Errorf("invalid human identity %q", s.Identity)
	}
	return nil
}
