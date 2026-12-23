package bus

import (
	"context"
	"encoding/json"

	"github.com/netbja/agent-bus-monitor/broker"
)

// DoctorKey (v0.15.1 §7.2) holds the last `roles doctor --publish` verdict
// per agent, for busmon, which reads Redis only. Not a project marker.
func DoctorKey(project string) string { return project + ":doctor" }

const doctorKey broker.Key = "doctor"

// ModelVerdict is one agent's configured, launched and used model, judged
// for the process PID (a relaunched agent is no longer concerned).
type ModelVerdict struct {
	PID        int    `json:"pid,omitempty"`
	Configured string `json:"configured,omitempty"`
	Launched   string `json:"launched,omitempty"`
	Used       string `json:"used,omitempty"`
	Verdict    string `json:"verdict"`
	Why        string `json:"why,omitempty"`
	At         int64  `json:"at"` // Unix ms, Redis TIME
}

// PutModelVerdicts replaces the published verdicts.
func (b *Bus) PutModelVerdicts(ctx context.Context, v map[string]ModelVerdict) error {
	c := broker.Change{Writes: []broker.Write{broker.Drop(doctorKey)}}
	for a, mv := range v {
		if !ValidName(a) {
			continue
		}
		row, err := stamped(mv)
		if err != nil {
			return err
		}
		c.Writes = append(c.Writes, broker.Put(doctorKey, broker.T(a), row.JSON()))
	}
	_, err := b.k.Apply(ctx, c)
	return err
}

// ModelVerdicts reads them.
func (b *Bus) ModelVerdicts(ctx context.Context) (map[string]ModelVerdict, error) {
	raw, err := b.fields(ctx, doctorKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ModelVerdict, len(raw))
	for a, s := range raw {
		var v ModelVerdict
		if json.Unmarshal([]byte(s), &v) == nil {
			out[a] = v
		}
	}
	return out, nil
}
