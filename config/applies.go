package config

import "strings"

// Applies is when a change of a key takes effect (settings-read-when): a
// change made in config.toml or busmon's Shift+C. It is the slowest of the
// key's readers: a key the dispatcher reads once at its start applies on
// service restart even when a command also reads it at each run. A service
// reads its env file when it starts, except where a reader reloads it at each
// call: the quota thresholds (serviceQuota) and the reload policy
// (serviceReloadPolicy), both live.
type Applies int

const (
	AppliesUnknown Applies = iota
	AppliesLive            // re-read while running: busmon at once, a service at its next pass
	AppliesRun             // read by a command each time it runs
	AppliesBusmon          // read when busmon starts
	AppliesService         // read when a service starts (dispatch, missions, holder)
	AppliesAgent           // read by an agent when it starts
)

func (a Applies) String() string {
	switch a {
	case AppliesLive:
		return "live"
	case AppliesRun:
		return "at the next run"
	case AppliesBusmon:
		return "on busmon restart"
	case AppliesService:
		return "on service restart"
	case AppliesAgent:
		return "on agent restart"
	}
	return ""
}

// Applies is when a change of k takes effect.
func (k *Key) Applies() Applies {
	if _, _, ok := ParseQuotaProviderKey(k.Name); ok { // read with the thresholds, each pass
		return AppliesLive
	}
	if strings.HasPrefix(k.Name, "sound.") { // busmon-sounds: Shift+C applies them at once
		return AppliesLive
	}
	return applies[k.Name]
}

// applies is each key's, from its read sites; TestEveryKeySaysWhenItApplies
// fails on a key without. Live in busmon: the keys busmon's applySetting
// applies at once. Live in the dispatcher: read inside a check or a pass
// (stall checks, merge queue, notifications, health, quota readings).
var applies = map[string]Applies{
	// busmon, applied at once by Shift+C (cmd/busmon applySetting)
	"waiting.popup_after": AppliesLive, "busmon.propose_team_start": AppliesLive, "waiting.snooze": AppliesLive, "waiting.bell": AppliesLive, "waiting.fade": AppliesLive,
	"display.theme": AppliesLive, "display.icons": AppliesLive, "display.graphs": AppliesLive, "display.rendering": AppliesLive,
	"compose.at_path": AppliesLive, "compose.context_key": AppliesLive, "display.date_format": AppliesLive, "display.follow": AppliesLive, "display.animations": AppliesLive,
	"chat.width": AppliesLive, "chat.timestamps": AppliesLive, "chat.backgrounds": AppliesLive, "chat.history_days": AppliesLive, // chat-ui-v2-plan §10: the next frame, the next thread opened
	"display.idle_view_after": AppliesLive, "display.follow_resume_after": AppliesLive, "display.confirm_quit": AppliesLive, "board.no_accept_after": AppliesLive, "board.stall_after": AppliesLive, "board.no_reply_after": AppliesLive,
	"projects.delete_files": AppliesLive, "projects.delete_backups": AppliesLive, "input.enter_sends": AppliesLive,
	// busmon, read at its start
	"display.limit": AppliesBusmon, "display.idle_hint_after": AppliesBusmon, "display.bg_warn_after": AppliesBusmon, "identity.as": AppliesBusmon, "person.name": AppliesBusmon,
	"updates.check": AppliesBusmon, "updates.auto": AppliesBusmon, "updates.window": AppliesBusmon, "updates.max_wait": AppliesBusmon,
	"updates.drain": AppliesRun, "updates.drain_timeout": AppliesRun, // read by each update and each drain step (quiet-update-drain §9)

	// master reads it with agentbus config at its boot
	"person.language": AppliesAgent,
	// the dispatcher, built once at its start
	"dispatch.context_alert": AppliesService, "dispatch.context_urgent": AppliesService, "dispatch.context_handoff_deadline": AppliesService,
	"dispatch.background_notice_after": AppliesService, "dispatch.prompt_grace": AppliesService, "dispatch.stuck_after": AppliesService,
	"dispatch.focus_notice": AppliesService, "dispatch.quota": AppliesService, "dispatch.quota_long_hold": AppliesService,
	"quota.claude.probe": AppliesService, "dispatch.tokens": AppliesService, "dispatch.auto_clear": AppliesService,
	"dispatch.pop_retire": AppliesService, "dispatch.pop_retire_after": AppliesService, "dev": AppliesService,
	"dispatch.self_repair": AppliesService, "dispatch.self_repair_every": AppliesService, "dispatch.self_repair_per_day": AppliesService, "dispatch.auto_pop_live_max": AppliesService,
	"history.keep_days": AppliesService, "history.max_mb": AppliesService, "audit.retention": AppliesLive, // read at each append
	"merge.approval_max": AppliesRun, // read by agentbus merge approved each time it runs
	// the concierge reads its context bounds at each answer; the person stream's
	// writer trims it at each write, as audit.retention (concierge step 2)
	"concierge.context_recent": AppliesRun, "concierge.context_read_max": AppliesRun,
	"concierge.person_maxlen": AppliesLive, "concierge.person_max_age": AppliesLive,
	"health.runaway.silent_after": AppliesService, "health.runaway.context_growth": AppliesService,
	"health.runaway.growth_span": AppliesService, "health.runaway.screen_repeats": AppliesService,
	// the holder at its start; missions reads the base at its start; a broker
	// connection is opened at a service's start
	"holder.scrollback": AppliesService, "dispatch.submit_wait": AppliesService, "dispatch.person_quiet": AppliesService,
	"delivery.base": AppliesRun, "broker.runtime": AppliesService, "broker.acl": AppliesService, "broker.reviewers": AppliesRun,
	// the dispatcher, re-read at each pass or check
	"dispatch.background_ignore": AppliesLive, "dispatch.quota_warn": AppliesLive, "dispatch.quota_drain": AppliesLive,
	"dispatch.quota_hold": AppliesLive, "dispatch.quota_max_age": AppliesLive, "dispatch.auto_compact": AppliesLive,
	"dispatch.stall_after": AppliesLive, "dispatch.clear_stall_after": AppliesLive, "dispatch.quiet_after": AppliesLive, "dispatch.answer_after": AppliesLive,
	"dispatch.idle_after": AppliesLive, "dispatch.master_idle_after": AppliesLive, "dispatch.checkback_max": AppliesLive,
	"dispatch.login_expiry_warn": AppliesLive, "dispatch.turn_stale_after": AppliesLive,
	"run.max_duration": AppliesLive, "run.max_deliveries": AppliesLive, "run.drain_max": AppliesLive,
	"ci.loop": AppliesLive, "ci.max_handoffs": AppliesLive, "mining.every_days": AppliesLive, "mining.every_prs": AppliesLive, "conflict.max_handoffs": AppliesLive, "check.max_tries": AppliesLive, "check.timeout": AppliesLive, "conflict.escalate_after": AppliesLive,
	"services.unplanned_restart": AppliesLive, "services.unplanned_max": AppliesLive, "services.unplanned_window": AppliesLive,
	"delivery.forge":  AppliesLive,
	"backup.schedule": AppliesLive, "backup.dir": AppliesLive, "backup.keep": AppliesLive, "backup.warn_after": AppliesLive,
	"backup.age_recipient": AppliesLive, "backup.after_command": AppliesLive, "backup.after_env": AppliesLive, "backup.after_timeout": AppliesLive,
	"notify.on": AppliesLive, "notify.targets": AppliesLive, "notify.events": AppliesLive, "notify.detail": AppliesLive,
	"notify.delay": AppliesLive, "notify.max_per_hour": AppliesLive, "notify.quiet": AppliesLive, "notify.quiet_exempt": AppliesLive,
	"health.disk_warn_pct": AppliesLive, "limits.warn_at": AppliesLive, "health.disk_warn_gib": AppliesLive, "health.disk_fail_pct": AppliesLive,
	"health.disk_fail_gib": AppliesLive, "limits.holder_drain_stale_after": AppliesLive, "plan.stale_after": AppliesLive, "models.source_max_age": AppliesLive,
	"run.place": AppliesRun, "run.any_platform": AppliesRun, "run.env": AppliesRun,
	"limits.command_memory": AppliesRun, "limits.command_slots": AppliesRun, "limits.command_wait": AppliesRun, "limits.command_time": AppliesRun, "limits.command_cpu": AppliesRun,
	// each writer, at each write
	"bus.report_max": AppliesLive, "bus.report_full_max": AppliesLive, "bus.verdict_max": AppliesLive,
	"bus.cap_challenge": AppliesLive, "bus.cap_verdict": AppliesLive, "bus.cap_report": AppliesLive, "bus.cap_directive": AppliesLive, "bus.caps": AppliesLive, "bus.read_clip": AppliesLive,
	// commands, at each run
	"services.manager": AppliesRun, "limits.holder_memory_max": AppliesRun, "limits.holder_memory_high": AppliesRun, "limits.holder_swap_max": AppliesRun, "limits.agent_memory_max": AppliesLive, "limits.holder_self_max": AppliesRun, "limits.agent_swap_max": AppliesLive, "attach.prefix": AppliesRun, "attach.bar": AppliesRun, "services.start_at_login": AppliesRun, "start.team": AppliesRun,
	"sentinel.reload": AppliesLive, "suspend.wait": AppliesRun, "suspend.auto_resume": AppliesRun, "board.wip_limit": AppliesRun, "board.coder_cap": AppliesRun,
	"code_intel.enabled": AppliesAgent, "code_intel.roles": AppliesAgent, "code_intel.read_only_roles": AppliesAgent, "delivery.push_lock": AppliesAgent, "code_intel.idle_stop": AppliesLive, "code_intel.max_backends": AppliesLive, "code_intel.backend_memory": AppliesLive, "code_intel.soft_memory_ok": AppliesLive, "retro.max_per_day": AppliesRun, "retro.prune_lines": AppliesRun, "onboarding.scope_min_tasks": AppliesRun,
	"delivery.single_approval": AppliesRun, "review.depth": AppliesRun, "delivery.small_max_lines": AppliesRun, "delivery.small_max_files": AppliesRun,
	"delivery.never_small": AppliesRun, "delivery.same_provider_ok": AppliesRun, "broker.image": AppliesRun,
}
