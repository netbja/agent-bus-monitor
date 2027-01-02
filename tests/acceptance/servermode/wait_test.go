package servermode

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

const (
	kills = 6                 // one more than the tries of a service
	pause = 30 * time.Second  // the longest time between two looks for the broker (§15)
	quiet = 100 * time.Second // left alone: a pause that doubles for ever is past it by then
)

// A service started before its broker waits for it, however often it is killed
// meanwhile, and works once the broker is there. Today it gives up for good at its
// fifth try, after about a minute. In classic, which has the same defect.
func TestAServiceWaitsForTheBroker(t *testing.T) {
	forStep(t, "smWait")
	inWorld(t, func(t *testing.T) {
		w := newWorld(t, "")
		at := ann.home + "/.local/share/agentbus/broker/broker.sock"
		up := func() *running {
			r := w.start("broker.log", w.as(ann, "agentbus", "broker", "run"))
			w.until(10*time.Second, func() string {
				k := w.askerBy(w.as(ann, "/usr/local/bin/agentbus-ask"), at)
				defer k.close()
				return k.refused
			})
			return r
		}
		open := func(p string) *asker {
			k := w.askerBy(w.as(ann, "/usr/local/bin/agentbus-ask"), at)
			w.taken("hello", k.hello(p))
			return k
		}
		b := up()
		w.taken("create", open("").do(wire.Request{Op: wire.OpCreate, Create: &wire.Create{Project: project}}))
		w.taken("the marker that up writes", open(project).do(apply(broker.Put("services", broker.T("installed"), broker.T(`{"kinds":["dispatch","missions"],"manager":"none","host":"h"}`)))))
		env := ann.home + "/.config/agentbus/services/" + project + ".env" // as up writes it
		w.write(env, "AGENT_BUS_PROJECT=\""+project+"\"\n", 0o600)
		for p := env; p != ann.home; p = filepath.Dir(p) {
			w.must(os.Chown(p, ann.uid, ann.gid))
		}
		b.stop()
		_ = os.Remove(at) // as after a reboot

		// As the unit does: started again after a failure, never after a clean end.
		kinds := map[string][]string{"dispatch": nil, "missions": {"--repo", ann.home}}
		now, starts := map[string]*running{}, map[string]int{}
		run := func(kind string) {
			argv := append([]string{"agentbus", "-p", project, "service", "run", kind, "--stderr"}, kinds[kind]...)
			now[kind] = w.start(kind+time.Now().Format("150405.000"), w.as(ann, argv...))
			starts[kind]++
		}
		for kind := range kinds {
			run(kind)
		}
		watch := func(most time.Duration, done func() bool) bool {
			for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
				for kind, r := range now {
					select {
					case err := <-r.end:
						r.end <- err
						if err == nil {
							t.Fatalf("%s ended for good:\n%s", kind, r.said())
						}
						run(kind)
					default:
					}
				}
				if done() {
					return true
				}
			}
			return false
		}
		if !watch(2*time.Minute, func() bool {
			over := true
			for kind, r := range now {
				waits := strings.Contains(strings.ToLower(r.said()), "waiting for the broker")
				if waits && starts[kind] <= kills {
					_ = r.cmd.Process.Kill()
				}
				over = over && waits && starts[kind] > kills
			}
			return over
		}) {
			t.Fatalf("a service does not say that it is waiting for the broker, started %v times:\n%s\n%s", starts, now["dispatch"].said(), now["missions"].said())
		}
		before := maps.Clone(starts)
		watch(quiet, func() bool { return false })
		if !maps.Equal(before, starts) {
			t.Errorf("left alone, they were started %v times, then %v", before, starts)
		}

		up()
		k := open(project)
		var last string
		ok := watch(pause+15*time.Second, func() bool {
			a := k.do(get(broker.All("services")))
			if a.Snapshot == nil {
				return false
			}
			for kind, r := range now {
				last = a.Snapshot.Found[0].Fields[kind]
				var rec struct {
					State string `json:"state"`
					PID   int    `json:"pid"`
				}
				_ = json.Unmarshal([]byte(last), &rec)
				if rec.PID != r.cmd.Process.Pid || rec.State == "" || rec.State == "failed" || rec.State == "gave-up" {
					return false
				}
			}
			return true
		})
		if !ok {
			t.Errorf("the broker is back and a service does not work, its record %q:\n%s\n%s", last, now["dispatch"].said(), now["missions"].said())
		}
	})
}
