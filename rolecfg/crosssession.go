package rolecfg

// CrossSessionDenies are the Claude Code tools that reach past the team:
// another session of the machine (ListAgents, SendMessage, SendToProject,
// SendToProjectContext), a cloud agent (RemoteTrigger), the account's phones
// (PushNotification). A message sent with them is on no stream, so no gate
// and no report sees it; the bus and `agentbus notify` carry the team's
// own. Every Claude Code launch denies them, whatever roles.toml says
// (Timon evaluation §1.4, timon-deny-tools). A bare name keeps a deferred
// tool from loading at all (probed on Claude Code 2.1.337).
var CrossSessionDenies = []string{"ListAgents", "SendMessage", "SendToProject", "SendToProjectContext", "RemoteTrigger", "PushNotification"}
