package service

import "strconv"

// HolderProc is how a service manager names one build's holder, for the
// person who must end one that gives no answer (dev-review D.6): its unit,
// its process and the command that ends it, with every agent still in it.
// agentbus prints the command and never runs it.
type HolderProc struct {
	Unit string
	PID  int // 0 none, or the manager could not say
	Stop string
}

// HolderDescriber is a manager that can name a holder's process. An error is
// a PID the manager could not give; Unit and Stop stand all the same.
type HolderDescriber interface {
	HolderProc(project, key string) (HolderProc, error)
}

func (m Systemd) HolderProc(project, key string) (HolderProc, error) {
	unit := HolderUnitName(project, key)
	st, err := m.showState(unit, m.holderPath(project, key))
	return HolderProc{Unit: unit, PID: st.PID, Stop: "systemctl --user stop " + unit}, err
}

func (m Launchd) HolderProc(project, key string) (HolderProc, error) {
	label := HolderLabel(project, key)
	st, err := m.jobState(label, m.holderPath(project, key))
	return HolderProc{Unit: label, PID: st.PID, Stop: "launchctl bootout gui/" + strconv.Itoa(m.UID) + "/" + label}, err
}
