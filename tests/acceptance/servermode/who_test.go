package servermode

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/wire"
)

// personOnly has one record of each kind that the person alone writes
// (bus/acl.go, aclPersonOnly, at 43ded4dd).
var personOnly = []broker.Key{"mergeyes:1-1", "mergequeue:said", "mergequeue:asked", "drainyes:1-1", "installyes:1-1", "retroyes:1-1", "person",
	"rejected", "person:pinned", "pophold", "promoteyes:1-1", "modelyes:1-1", "guardyes:1-1", "restored"}

// inBoth runs f in a simple and in a secure world, its broker up and the project there.
func inBoth(t *testing.T, f func(t *testing.T, w *World)) {
	t.Helper()
	forStep(t, "smBroker")
	inWorld(t, func(t *testing.T) {
		for _, mode := range []string{"simple", "secure"} {
			t.Run(mode, func(t *testing.T) {
				w := newWorld(t, mode)
				w.broker()
				w.create(project)
				f(t, w)
			})
		}
	})
}

func (w *World) denied(what string, a wire.Answer) string {
	w.t.Helper()
	if a.Error == nil || a.Error.Kind != "denied" {
		w.t.Errorf("%s: wanted denied, got %+v", what, a)
		return ""
	}
	return a.Error.Text
}

func (w *World) taken(what string, a wire.Answer) {
	w.t.Helper()
	if a.Error != nil {
		w.t.Errorf("%s: %s %s", what, a.Error.Kind, a.Error.Text)
	}
}

// foundBy is a broker.Found with whose it is: "person", beside what it holds.
type foundBy struct {
	Person string `json:"person"`
	Span   []struct {
		Person string `json:"person"`
	} `json:"span"`
}

func rawFound(t *testing.T, answer []byte) []foundBy {
	t.Helper()
	var a struct {
		Snapshot struct {
			Found []foundBy `json:"found"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(answer, &a); err != nil || len(a.Snapshot.Found) == 0 {
		t.Fatalf("%v: %s", err, answer)
	}
	return a.Snapshot.Found
}

// value is what k reads as, by ann.
func (w *World) value(k broker.Key) broker.Found {
	w.t.Helper()
	o := w.open(ann, project)
	defer o.close()
	a := o.do(get(broker.Value(k)))
	if a.Error != nil || a.Snapshot == nil || len(a.Snapshot.Found) != 1 {
		w.t.Fatalf("get %s: %+v", k, a)
	}
	return a.Snapshot.Found[0]
}

func (w *World) absent(keys ...broker.Key) {
	w.t.Helper()
	for _, k := range keys {
		if f := w.value(k); f.Exists {
			w.t.Errorf("%s was written: %q", k, f.Value)
		}
	}
}

// Nobody but a person writes what is the person's, whatever carries the write, and a
// refused request writes none of what it asked. What is everybody's, the team writes.
func TestYesIsAPersons(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		for _, a := range []account{team, w.keeper, root} {
			o := w.asker(a)
			if h := o.hello(project); h.Error != nil {
				if a.name == team.name {
					t.Fatalf("the team says hello: %+v", h.Error)
				}
				o.close()
				continue // let in or not, it has no yes
			}
			for _, k := range personOnly {
				w.denied(fmt.Sprintf("%s writes %s", a.name, k), o.do(apply(set("note", "beside it"), set(k, "yes"))))
				w.denied(fmt.Sprintf("%s drops %s", a.name, k), o.do(apply(broker.Drop(k))))
			}
			w.absent(append([]broker.Key{"note"}, personOnly...)...)
			o.close()
		}

		agent := w.open(team, project)
		// In the change that an acknowledgement carries.
		w.taken("the team appends", agent.do(apply(set("lease", "c"), broker.Append("cmd", broker.AppendOptions{Keep: broker.KeepLast, Last: 100}, broker.Pair{Name: "text", Value: broker.T("hi")}), broker.OpenReader("cmd", "coder", "0-0"))))
		got := agent.do(wire.Request{Op: wire.OpTake, Take: &broker.TakeRequest{Journal: "cmd", Reader: "coder", Consumer: "c", Lease: broker.ValueIs("lease", "c")}})
		if got.Taken == nil {
			t.Fatalf("the team takes: %+v", got.Error)
		}
		ack := func(ws ...broker.Write) wire.Request {
			return wire.Request{Op: wire.OpAck, Ack: &broker.AckRequest{Journal: "cmd", Reader: "coder", ID: got.Taken.ID, Change: broker.Change{Writes: ws}}}
		}
		w.denied("the team acknowledges with a yes", agent.do(ack(set("mergeyes:1-1", "yes"))))
		w.absent("mergeyes:1-1")
		w.taken("the team acknowledges, which the refusal left to do", agent.do(ack(set("note", "done"))))

		// In the first records of a new project.
		admin := w.open(team, "")
		w.denied("the team creates a project with a yes in it", admin.do(wire.Request{Op: wire.OpCreate, Create: &wire.Create{Project: "forged", First: []broker.Write{set("mergeyes:1-1", "yes")}}}))
		mine := w.open(ann, "")
		for _, p := range mine.do(wire.Request{Op: wire.OpProjects}).Projects {
			if p.Name == "forged" {
				t.Error("the refused create made its project")
			}
		}

		person := w.open(ann, project)
		for _, k := range personOnly {
			w.taken("ann writes "+string(k), person.do(apply(set(k, "yes"))))
			if f := w.value(k); f.Value != "yes" {
				t.Errorf("%s reads %+v", k, f)
			}
		}
		w.denied("the team changes ann's yes", agent.do(apply(set("mergeyes:1-1", "no"))))
		w.denied("the team makes ann's yes last", agent.do(apply(broker.Expire("mergeyes:1-1", 100*time.Hour))))
		if f := w.value("mergeyes:1-1"); f.Value != "yes" {
			t.Errorf("ann's yes reads %+v", f)
		}
	})
}

// A whole file put in a project's place may hold a yes, and a deletion loses them: never
// the team's.
func TestRestoreAndDeletionAreNotTheTeams(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		o := w.open(ann, project)
		w.taken("ann writes", o.do(apply(set("note", "before"))))
		var file []byte
		for a := o.do(wire.Request{Op: wire.OpSave}); ; a = o.next() {
			if a.Error != nil {
				t.Fatalf("save: %+v", a.Error)
			}
			if a.Saved != nil {
				break
			}
			file = append(file, a.Part...)
		}
		w.taken("ann writes again", o.do(apply(set("note", "after"))))
		o.close()
		restore := func(a account) wire.Answer {
			k := w.open(a, "")
			defer k.close()
			for part := file; len(part) > 0; {
				n := min(len(part), wire.MaxPart)
				if r := k.do(wire.Request{Op: wire.OpPart, Part: part[:n]}); r.Error != nil {
					return r
				}
				part = part[n:]
			}
			return k.do(wire.Request{Op: wire.OpRestore, Restore: &wire.Restore{Project: project, Bytes: int64(len(file)), Replace: true}})
		}
		w.denied("the team restores", restore(team))
		if f := w.value("note"); f.Value != "after" {
			t.Errorf("after the refused restore: %+v", f)
		}
		k := w.open(team, "")
		w.denied("the team deletes", k.do(wire.Request{Op: wire.OpDelete, Delete: &wire.Delete{Project: project}}))
		k.close()
		if f := w.value("note"); f.Value != "after" {
			t.Errorf("after the refused deletion: %+v", f)
		}
		if w.mode == "secure" {
			// Nobody can say what was done to a file that left the keeper: root alone puts
			// one back. A person restores the keeper's own copies, by name (S2a).
			w.denied("ann restores a file of her own", restore(ann))
			if f := w.value("note"); f.Value != "after" {
				t.Errorf("after ann's refused restore: %+v", f)
			}
			w.taken("root restores", restore(root))
		} else {
			w.taken("ann restores", restore(ann))
		}
		if f := w.value("note"); f.Value != "before" {
			t.Errorf("after the restore: %+v", f)
		}
		k = w.open(bob, "")
		defer k.close()
		w.taken("bob deletes", k.do(wire.Request{Op: wire.OpDelete, Delete: &wire.Delete{Project: project}}))
	})
}

// The list of root's says who is a person, and nothing else does: not the system's
// accounts, not the groups, not the moment the connection was opened.
func TestThePeopleAreTheListOfRoots(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		yes := apply(set("mergeyes:1-1", "yes"))

		b := w.open(bob, project)
		w.taken("bob, whom only LDAP knows", b.do(yes))

		c := w.asker(cat)
		if why := w.denied("cat, in the groups and not in the list, says hello", c.hello(project)); !strings.Contains(why, etc+"/people") {
			t.Errorf("cat is not told of %s/people: %q", etc, why)
		}
		if e := w.asker(eve); e.refused != "permission denied" {
			t.Errorf("eve, in no group: %q", e.refused)
		}

		a := w.open(ann, project)
		w.taken("ann", a.do(yes))
		w.people(bob)
		w.denied("ann, taken out, asks on the connection she had", a.do(get(broker.Value("mergeyes:1-1"))))
		w.denied("ann, taken out, comes again", w.asker(ann).hello(project))
		w.taken("bob stays", b.do(yes))
		w.people(ann, bob, cat)
		w.taken("cat, put in the list", w.open(cat, project).do(yes))

		// A mistake of root's does not make a person of the team, the keeper or root.
		w.people(ann, team, w.keeper, root)
		for _, x := range []account{team, w.keeper, root} {
			k := w.asker(x)
			k.hello(project)
			if r := k.do(yes); r.Error == nil {
				t.Errorf("%s, written in the list, gave a yes", x.name)
			}
		}
	})
}

// A yes, and each word of a person, says whose it is, from the account and not from
// what the client wrote.
func TestAPersonsRecordNamesThem(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		a, b, agent := w.open(ann, project), w.open(bob, project), w.open(team, project)
		word := func(text string) broker.Write {
			return broker.Append("person", broker.AppendOptions{Keep: broker.KeepLast, Last: 100}, broker.Pair{Name: "person", Value: broker.T("cat")}, broker.Pair{Name: "text", Value: broker.T(text)})
		}
		w.taken("ann", a.do(apply(set("mergeyes:1-1", `{"by":"bob"}`), broker.Put("pophold", broker.T("coder"), broker.T("1")), word("one"))))
		w.taken("bob", b.do(apply(set("mergeyes:2-2", "yes"), word("two"))))
		w.taken("the team", agent.do(apply(set("note", "x"))))
		// Read by the team: the audit is not for the people alone.
		got := agent.do(get(broker.Value("mergeyes:1-1"), broker.Value("mergeyes:2-2"), broker.Value("note"), broker.All("pophold"), broker.Span("person")))
		w.taken("the team reads", got)
		said := agent.raw
		found := rawFound(t, said)
		for i, want := range []string{"ann", "bob", "", "ann"} {
			if found[i].Person != want {
				t.Errorf("record %d is %q's, wanted %q: %s", i, found[i].Person, want, said)
			}
		}
		if s := found[4].Span; len(s) != 2 || s[0].Person != "ann" || s[1].Person != "bob" {
			t.Errorf("the words are of %+v", s)
		}
		// Written again by another, it is the other's.
		w.taken("bob writes over ann's", b.do(apply(set("mergeyes:1-1", "yes"))))
		agent.do(get(broker.Value("mergeyes:1-1")))
		if f := rawFound(t, agent.raw); f[0].Person != "bob" {
			t.Errorf("ann's yes, given again by bob, is %q's", f[0].Person)
		}
	})
}

// A person's account is not enough when what asks says that it is an agent's client, or
// carries somebody from elsewhere. An ssh session above it is a person's every day.
func TestWhatRunsUnderAPerson(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		const at = "/usr/local/bin/agentbus-ask"
		w.write("/usr/local/bin/claude", "#!/bin/sh\n"+at+"\nexit $?\n", 0o755)
		w.must(copyTo(at, "/usr/local/bin/sshd-session"))
		yes := apply(set("mergeyes:1-1", "yes"))
		give := func(c *exec.Cmd) wire.Answer {
			k := w.askerBy(c, socket)
			defer k.close()
			w.taken("hello", k.hello(project))
			return k.do(yes)
		}
		if why := w.denied("under claude", give(w.as(ann, "/usr/local/bin/claude"))); !strings.Contains(why, "claude") {
			t.Errorf("under claude, told %q", why)
		}
		if why := w.denied("through a tunnel", give(w.as(ann, "/bin/bash", "-c", `exec -a "sshd-session: ann" /usr/local/bin/sshd-session`))); !strings.Contains(why, "ssh") {
			t.Errorf("through a tunnel, told %q", why)
		}
		w.absent("mergeyes:1-1")
		c := w.as(ann, "/bin/bash", "-c", `exec -a "sshd-session: ann@pts/0" /bin/bash -c "`+at+`; exit \$?"`)
		w.taken("from an ssh session", give(c))
	})
}

// Where the system hides who asks, no yes is taken, and the message says why.
func TestHiddenProcesses(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		hidePIDs(t)
		k := w.open(ann, project)
		if why := w.denied("with hidepid", k.do(apply(set("mergeyes:1-1", "yes")))); !strings.Contains(why, "/proc") {
			t.Errorf("with hidepid, told %q", why)
		}
		w.taken("what is not a yes", k.do(apply(set("note", "x"))))
	})
}

// The files are the keeper's alone, and the socket is not among them.
func TestFilesAreTheKeepers(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		o := w.open(ann, project)
		w.taken("ann", o.do(apply(set("note", "x"))))
		files := 0
		w.must(filepath.WalkDir(data, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.Mode().Perm()&0o077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(w.keeper.uid) {
				t.Errorf("%s is %v, of uid %d", p, info.Mode(), info.Sys().(*syscall.Stat_t).Uid)
			}
			if d.Type()&fs.ModeSocket != 0 {
				t.Errorf("a socket among the data: %s", p)
			}
			if strings.HasSuffix(p, project+".db") {
				files++
				out, err := w.run(team, "/bin/cat", p)
				if opened := err == nil; opened != (w.mode == "simple") {
					t.Errorf("in %s, the team opens %s: %v %.80s", w.mode, p, err, out)
				}
			}
			return nil
		}))
		if files != 1 {
			t.Errorf("%d files of %s under %s", files, project, data)
		}
		for p, want := range map[string]os.FileMode{socket: 0o660, filepath.Dir(socket): 0o750} {
			info, err := os.Lstat(p)
			w.must(err)
			if st := info.Sys().(*syscall.Stat_t); info.Mode().Perm() != want || st.Gid != uint32(busGroup) {
				t.Errorf("%s is %v of group %d, wanted %v of %d", p, info.Mode(), st.Gid, want, busGroup)
			}
		}
	})
}

// agentbus finds the installation by its file, with nothing to set.
func TestTheCommandLineFindsTheKeeper(t *testing.T) {
	inBoth(t, func(t *testing.T, w *World) {
		if out, err := w.run(team, "agentbus", "-p", project, "idea", "add", "one door"); err != nil {
			t.Fatalf("the team adds an idea: %v\n%s", err, out)
		}
		if out, err := w.run(ann, "agentbus", "-p", project, "idea", "list"); err != nil || !strings.Contains(out, "one door") {
			t.Errorf("ann lists the ideas: %v\n%s", err, out)
		}
		// The same name in ann's own folder: neither is taken for the other.
		own := ann.home + "/.local/share/agentbus/broker/" + project + ".db"
		w.must(os.MkdirAll(filepath.Dir(own), 0o700))
		w.must(os.WriteFile(own, nil, 0o600))
		for p := own; p != ann.home; p = filepath.Dir(p) {
			w.must(os.Chown(p, ann.uid, ann.gid))
		}
		out, err := w.run(ann, "agentbus", "-p", project, "idea", "list")
		if err == nil || !strings.Contains(out, own) || !strings.Contains(out, socket) {
			t.Errorf("two projects of one name, and ann is not told of both places: %v\n%s", err, out)
		}
	})
}

// A socket that is not the keeper's gets nothing of what was to be said.
func TestAnImpostorIsToldNothing(t *testing.T) {
	forStep(t, "smBroker")
	inWorld(t, func(t *testing.T) {
		w := newWorld(t, "secure")
		ln, err := net.Listen("unix", socket) // of root, who is not the keeper
		w.must(err)
		defer ln.Close()
		w.must(os.Chmod(socket, 0o666))
		heard := make(chan string, 16)
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
				b := make([]byte, 4096)
				n, _ := c.Read(b)
				heard <- string(b[:n])
				c.Close()
			}
		}()
		out, err := w.run(ann, "agentbus", "-p", project, "idea", "add", "a secret idea")
		if err == nil || !strings.Contains(out, "uid 0") {
			t.Errorf("ann is not told who serves the socket: %v\n%s", err, out)
		}
		select {
		case s := <-heard:
			if s != "" {
				t.Errorf("the impostor heard %q", s)
			}
		case <-time.After(3 * time.Second):
			t.Error("agentbus did not even look at the socket")
		}
	})
}

// With no installation, the account that runs the broker is the only one it serves, and
// a yes is judged as before: by what runs the process.
func TestClassicIsUntouched(t *testing.T) {
	forStep(t, "smBroker")
	inWorld(t, func(t *testing.T) {
		w := newWorld(t, "")
		dir := ann.home + "/.local/share/agentbus/broker"
		at := dir + "/broker.sock"
		w.start("broker.log", w.as(ann, "agentbus", "broker", "run"))
		w.until(10*time.Second, func() string {
			if _, err := os.Stat(at); err != nil {
				return err.Error()
			}
			return ""
		})
		open := func(p string, env ...string) *asker {
			c := w.as(ann, "/usr/local/bin/agentbus-ask")
			c.Env = append(c.Env, env...)
			k := w.askerBy(c, at)
			w.taken("hello", k.hello(p))
			return k
		}
		w.taken("create", open("").do(wire.Request{Op: wire.OpCreate, Create: &wire.Create{Project: project}}))
		yes := apply(set("mergeyes:1-1", "yes"))
		w.denied("an agent's yes", open(project, "AGENT_BUS_AGENT=coder").do(yes))
		mine := open(project)
		w.taken("ann's yes", mine.do(yes))
		mine.do(get(broker.Value("mergeyes:1-1")))
		if f := rawFound(t, mine.raw); f[0].Person != "" {
			t.Errorf("classic names a person: %s", mine.raw)
		}
		if k := w.askerBy(w.as(root, "/usr/local/bin/agentbus-ask"), at); k.hello(project).Hello != nil {
			t.Error("another account was let in")
		}
		if out, err := w.run(ann, "agentbus", "-p", project, "idea", "add", "mine"); err != nil {
			t.Errorf("ann's agentbus: %v\n%s", err, out)
		}
		for p, want := range map[string]os.FileMode{at: 0o600, dir: 0o700} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v %v, wanted %v", p, info.Mode(), err, want)
			}
		}
	})
}
