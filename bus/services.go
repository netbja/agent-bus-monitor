package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/netbja/agent-bus-monitor/broker"
)

// v0.12: dispatch and missions run as user services (systemd --user, launchd),
// not as terminals. Their state lives in {p}:services so busmon can show it
// from any machine: one JSON field per service kind, plus the "installed"
// marker written by `agentbus up`.

// ServicesInstalledField is the marker field: without it a service record is
// never written and a service exits ("project gone"), so a deleted project is
// not resurrected by a service that outlived it.
const ServicesInstalledField = "installed"

// ServicesKey is the {p}:services hash.
func ServicesKey(project string) string { return project + ":services" }

const servicesKey broker.Key = "services"

// ServicesInstall is what `agentbus up` recorded: which services, under which
// manager, on which host.
type ServicesInstall struct {
	Kinds   []string `json:"kinds"`
	Manager string   `json:"manager"`
	Host    string   `json:"host"`
	At      int64    `json:"at,omitempty"`
}

// ServiceRecord is one service's last published state. At is Redis TIME in
// unix milliseconds, stamped by the write.
type ServiceRecord struct {
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	At     int64  `json:"at,omitempty"`
	PID    int    `json:"pid,omitempty"`
	Host   string `json:"host,omitempty"`
	Error  string `json:"error,omitempty"`
	Log    string `json:"log,omitempty"`
	// Build is the build the service runs (holder.BuildID), so an install
	// can tell which services still run the previous one (P2-13); "" for a
	// service started before builds were recorded.
	Build string `json:"build,omitempty"`
}

// putService writes v, stamped, into field; with mustExist only while the
// record is there, false when it is not.
func (b *Bus) putService(ctx context.Context, field string, v any, mustExist bool) (bool, error) {
	rec, err := stamped(v)
	if err != nil {
		return false, err
	}
	c := broker.Change{Writes: []broker.Write{broker.Put(servicesKey, broker.T(field), rec.JSON())}}
	if mustExist {
		c.Guards = []broker.Guard{broker.Present(servicesKey)}
	}
	_, err = b.k.Apply(ctx, c)
	if errors.Is(err, broker.ErrConflict) {
		return false, nil
	}
	return err == nil, err
}

// MarkServicesInstalled writes the marker; only `agentbus up` calls it.
func (b *Bus) MarkServicesInstalled(ctx context.Context, inst ServicesInstall) error {
	_, err := b.putService(ctx, ServicesInstalledField, inst, false)
	return err
}

// PutServiceState records one service's state. It writes nothing, and returns
// false, when the marker is gone: the project was deleted (or never set up).
func (b *Bus) PutServiceState(ctx context.Context, kind string, rec ServiceRecord) (bool, error) {
	if !ValidName(kind) || kind == ServicesInstalledField {
		return false, fmt.Errorf("invalid service kind %q", kind)
	}
	rec.Error = SanitizeReportMessage(rec.Error)
	rec.Detail = SanitizeReportMessage(rec.Detail)
	return b.putService(ctx, kind, rec, true)
}

// ServicesInstalled reports whether the marker is present.
func (b *Bus) ServicesInstalled(ctx context.Context) (bool, error) {
	got, err := b.k.Get(ctx, broker.Fields(servicesKey, ServicesInstalledField))
	if err != nil {
		return false, err
	}
	_, ok := got.Found[0].Fields[ServicesInstalledField]
	return ok, nil
}

// ServiceStates returns the marker (nil when absent) and every service record.
// A field that does not decode is skipped.
func (b *Bus) ServiceStates(ctx context.Context) (*ServicesInstall, map[string]ServiceRecord, error) {
	all, err := b.fields(ctx, servicesKey)
	if err != nil {
		return nil, nil, err
	}
	var inst *ServicesInstall
	recs := make(map[string]ServiceRecord, len(all))
	for k, v := range all {
		if k == ServicesInstalledField {
			var i ServicesInstall
			if json.Unmarshal([]byte(v), &i) == nil {
				inst = &i
			}
			continue
		}
		var r ServiceRecord
		if json.Unmarshal([]byte(v), &r) == nil {
			recs[k] = r
		}
	}
	return inst, recs, nil
}

// ClearServices removes the marker and every record (service remove).
func (b *Bus) ClearServices(ctx context.Context) error {
	return b.drop(ctx, servicesKey)
}
