package config

import "strings"

// Group is a key's theme on busmon's settings page (spec
// docs/superpowers/specs/2026-11-01-busmon-config-page-mockups.md, "Groups"):
// not always the key's first segment (waiting.fade is Display, updates.* is
// Attention).
type Group string

const (
	GroupDisplay       Group = "Display"
	GroupAttention     Group = "Attention"
	GroupIdentity      Group = "Identity"
	GroupServices      Group = "Services"
	GroupQuotas        Group = "Quotas" // quota-settings §9.2: the thresholds, one table
	GroupHealth        Group = "Health"
	GroupBackup        Group = "Backup"
	GroupNotifications Group = "Notifications"
	GroupBusCaps       Group = "Bus caps"
	GroupProjects      Group = "Projects"
)

// Groups is the page's order.
var Groups = []Group{GroupDisplay, GroupAttention, GroupIdentity, GroupNotifications, GroupServices, GroupQuotas, GroupHealth, GroupBackup, GroupProjects, GroupBusCaps}

// groups is each key's group; TestEveryKeyHasItsGroup fails on a key without.
var groups = map[string]Group{
	"display.theme": GroupDisplay, "display.confirm_quit": GroupDisplay, "display.icons": GroupDisplay, "display.graphs": GroupDisplay, "display.rendering": GroupDisplay, "display.limit": GroupDisplay, "display.idle_hint_after": GroupDisplay, "display.bg_warn_after": GroupDisplay, "display.idle_view_after": GroupDisplay, "board.no_accept_after": GroupDisplay, "board.no_reply_after": GroupDisplay, "board.stall_after": GroupDisplay, "compose.at_path": GroupDisplay, "compose.context_key": GroupDisplay, "input.enter_sends": GroupDisplay, "display.date_format": GroupDisplay, "display.follow": GroupDisplay, "display.animations": GroupDisplay, "chat.width": GroupDisplay, "chat.timestamps": GroupDisplay, "chat.backgrounds": GroupDisplay, "chat.history_days": GroupDisplay, "display.follow_resume_after": GroupDisplay, "attach.prefix": GroupDisplay, "attach.bar": GroupDisplay, "waiting.fade": GroupDisplay,
	"waiting.popup_after": GroupAttention, "busmon.propose_team_start": GroupAttention, "waiting.snooze": GroupAttention, "waiting.bell": GroupAttention,
	"updates.check": GroupAttention, "updates.auto": GroupAttention, "updates.window": GroupAttention, "updates.max_wait": GroupAttention, "updates.drain": GroupAttention, "updates.drain_timeout": GroupAttention, "dispatch.focus_notice": GroupAttention,
	"identity.as": GroupIdentity, "person.name": GroupIdentity, "person.language": GroupIdentity, "start.team": GroupIdentity,
	"dispatch.context_alert": GroupServices, "dispatch.context_urgent": GroupServices, "dispatch.context_handoff_deadline": GroupServices, "dispatch.prompt_grace": GroupServices, "dispatch.stuck_after": GroupServices, "dispatch.quota": GroupServices,
	"dispatch.quota_warn": GroupQuotas, "dispatch.quota_drain": GroupQuotas, "dispatch.quota_hold": GroupQuotas, "dispatch.quota_max_age": GroupServices,
	"dispatch.quota_long_hold": GroupServices, "quota.claude.probe": GroupServices, "dispatch.tokens": GroupServices, "dispatch.auto_clear": GroupServices, "dispatch.auto_compact": GroupServices,
	"dispatch.pop_retire": GroupServices, "dispatch.pop_retire_after": GroupServices, "dispatch.stall_after": GroupServices, "dispatch.clear_stall_after": GroupServices, "dispatch.quiet_after": GroupServices, "dispatch.answer_after": GroupServices, "dispatch.idle_after": GroupServices, "dispatch.master_idle_after": GroupServices, "dispatch.checkback_max": GroupServices, "dispatch.login_expiry_warn": GroupServices, "run.max_duration": GroupServices, "run.max_deliveries": GroupServices, "run.drain_max": GroupServices, "ci.loop": GroupServices, "ci.max_handoffs": GroupServices, "mining.every_days": GroupServices, "mining.every_prs": GroupServices, "conflict.max_handoffs": GroupServices, "check.max_tries": GroupServices, "check.timeout": GroupServices, "conflict.escalate_after": GroupServices,
	"dispatch.turn_stale_after": GroupServices, "dev": GroupServices, "dispatch.self_repair": GroupServices, "dispatch.self_repair_every": GroupServices, "dispatch.self_repair_per_day": GroupServices, "dispatch.auto_pop_live_max": GroupServices, "services.start_at_login": GroupServices, "services.unplanned_restart": GroupServices, "services.unplanned_max": GroupServices, "services.unplanned_window": GroupServices, "services.manager": GroupServices, "history.keep_days": GroupServices, "history.max_mb": GroupServices, "audit.retention": GroupServices, "merge.approval_max": GroupServices, "sentinel.reload": GroupServices, "suspend.wait": GroupServices, "suspend.auto_resume": GroupServices,
	"holder.scrollback": GroupServices, "limits.holder_memory_max": GroupServices, "limits.holder_memory_high": GroupServices, "limits.holder_swap_max": GroupServices, "limits.agent_memory_max": GroupServices, "limits.holder_self_max": GroupServices, "limits.agent_swap_max": GroupServices, "dispatch.submit_wait": GroupServices, "dispatch.person_quiet": GroupServices,
	"board.wip_limit": GroupServices, "board.coder_cap": GroupServices, "code_intel.enabled": GroupServices, "code_intel.roles": GroupServices, "code_intel.read_only_roles": GroupServices, "code_intel.idle_stop": GroupServices, "code_intel.max_backends": GroupServices, "code_intel.backend_memory": GroupServices, "code_intel.soft_memory_ok": GroupServices, "retro.max_per_day": GroupServices, "retro.prune_lines": GroupServices, "onboarding.scope_min_tasks": GroupServices, "delivery.forge": GroupServices, "delivery.base": GroupServices, "delivery.single_approval": GroupServices, "delivery.small_max_lines": GroupServices, "delivery.small_max_files": GroupServices, "delivery.never_small": GroupServices, "review.depth": GroupServices, "delivery.push_lock": GroupServices, "delivery.same_provider_ok": GroupServices, "broker.runtime": GroupServices, "broker.acl": GroupServices, "broker.reviewers": GroupServices, "broker.image": GroupServices,
	"run.place": GroupServices, "run.any_platform": GroupServices, "run.env": GroupServices,
	"limits.command_memory": GroupServices, "limits.command_slots": GroupServices, "limits.command_wait": GroupServices, "limits.command_time": GroupServices, "limits.command_cpu": GroupServices,
	"concierge.context_recent": GroupServices, "concierge.context_read_max": GroupServices, "concierge.person_maxlen": GroupServices, "concierge.person_max_age": GroupServices,
	"health.disk_warn_pct": GroupHealth, "limits.holder_drain_stale_after": GroupHealth, "plan.stale_after": GroupHealth, "health.disk_warn_gib": GroupHealth, "health.disk_fail_pct": GroupHealth,
	"health.disk_fail_gib": GroupHealth, "limits.warn_at": GroupHealth, "health.runaway.silent_after": GroupHealth, "health.runaway.context_growth": GroupHealth,
	"health.runaway.growth_span": GroupHealth, "dispatch.background_notice_after": GroupHealth, "dispatch.background_ignore": GroupHealth, "health.runaway.screen_repeats": GroupHealth, "models.source_max_age": GroupHealth,
	"backup.schedule": GroupBackup, "backup.dir": GroupBackup, "backup.keep": GroupBackup, "backup.warn_after": GroupBackup, "backup.age_recipient": GroupBackup,
	"backup.after_command": GroupBackup, "backup.after_env": GroupBackup, "backup.after_timeout": GroupBackup,
	"notify.on": GroupNotifications, "notify.targets": GroupNotifications, "notify.events": GroupNotifications, "notify.detail": GroupNotifications,
	"notify.delay": GroupNotifications, "notify.max_per_hour": GroupNotifications, "notify.quiet": GroupNotifications, "notify.quiet_exempt": GroupNotifications,
	"projects.delete_files": GroupProjects, "projects.delete_backups": GroupProjects,
	"bus.report_max": GroupBusCaps, "bus.report_full_max": GroupBusCaps, "bus.verdict_max": GroupBusCaps,
	"bus.cap_challenge": GroupBusCaps, "bus.cap_verdict": GroupBusCaps, "bus.cap_report": GroupBusCaps, "bus.cap_directive": GroupBusCaps, "bus.caps": GroupBusCaps, "bus.read_clip": GroupBusCaps,
}

// Group is k's group on the settings page; "" for a key not placed yet.
func (k *Key) Group() Group {
	if _, _, ok := ParseQuotaProviderKey(k.Name); ok { // quota.<provider>.<level>, any provider
		return GroupQuotas
	}
	if strings.HasPrefix(k.Name, "sound.") { // busmon-sounds: mode, volume, events, quiet, file.<event>
		return GroupAttention
	}
	return groups[k.Name]
}
