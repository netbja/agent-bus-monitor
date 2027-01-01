package noderun

import (
	"context"
	"errors"
	"runtime"
	"time"
)

// answerIn is how long a node has to say what it is; once one has a free
// slot, the silent ones have stragglerIn more. Variables: tests shorten them.
var (
	answerIn    = 5 * time.Second
	stragglerIn = time.Second
)

// State is what a node says of itself.
type State struct {
	Build, OS, Arch, Cores string
	Most, Free             int
	Report                 *Report
	Mine                   *Copies
	Took                   time.Duration // from ssh's start to the answer
}

// Left is a node that Pick did not take. Down is one that gave no answer: not
// worth asking again at once.
type Left struct {
	Node Node
	Why  string
	Down bool
}

// Pick asks every node at once and gives a link to the one with the most free
// slots, the first of nodes among equals; nil when none has one. Only nodes of
// this system and architecture count, unless anyPlatform.
func Pick(ctx context.Context, d Deps, nodes []Node, anyPlatform bool) (*Link, Node, []Left) {
	type answer struct {
		i    int
		l    *Link
		free int
		left *Left
	}
	answers := make(chan answer, len(nodes))
	cancels := make([]context.CancelFunc, len(nodes))
	for i, n := range nodes {
		// Its own context: a link that is not taken is cut by it, and read by
		// nobody else.
		var nctx context.Context
		nctx, cancels[i] = context.WithCancel(ctx)
		d := d
		d.Node = n
		go func() {
			l, st, err := probe(nctx, d, hello{})
			a := answer{i: i, l: l, free: st.Free}
			switch {
			case err != nil:
				var r refusal
				a.left = &Left{n, err.Error(), !errors.As(err, &r)}
			case st.Most == 0:
				a.left = &Left{n, "an older agentbus (build " + st.Build + ") that does not say its slots", false}
			case !anyPlatform && (st.OS != runtime.GOOS || st.Arch != runtime.GOARCH):
				a.left = &Left{n, "another system (" + Visible(st.OS+"/"+st.Arch) + "; run.any_platform)", false}
			case st.Free < 1:
				a.left = &Left{n, "no free slot", false}
			}
			if a.left != nil && l != nil {
				l.close()
				a.l = nil
			}
			answers <- a
		}()
	}
	heard := make([]*answer, len(nodes))
	end := time.NewTimer(answerIn)
	defer end.Stop()
	best := -1
	for n := 0; n < len(nodes); n++ {
		select {
		case a := <-answers:
			heard[a.i] = &a
			if a.left == nil && (best < 0 || a.free > heard[best].free || a.free == heard[best].free && a.i < best) {
				if best < 0 {
					end.Reset(stragglerIn)
				}
				best = a.i
			}
			continue
		case <-end.C:
		case <-ctx.Done():
		}
		break
	}
	var lefts []Left
	silent := 0
	for i, a := range heard {
		switch {
		case i == best:
			continue
		case a == nil:
			silent++
			// Only a full wait proves that it is down: the short one is
			// this run's hurry.
			lefts = append(lefts, Left{nodes[i], "no answer", best < 0 && ctx.Err() == nil})
		case a.left != nil:
			lefts = append(lefts, *a.left)
		default:
			go a.l.close()
		}
		if a == nil {
			cancels[i]()
		}
	}
	go func() { // a late one is closed
		for range silent {
			if a := <-answers; a.l != nil {
				a.l.close()
			}
		}
	}()
	if best < 0 {
		return nil, Node{}, lefts
	}
	return heard[best].l, nodes[best], lefts
}

// probe opens a link and asks what the node is. The link is nil with an error.
func probe(ctx context.Context, d Deps, h hello) (*Link, State, error) {
	start := time.Now()
	l, err := dial(ctx, d)
	if err != nil {
		return nil, State{}, err
	}
	h.Proto, h.Build, h.Node, h.Dir, h.Host, h.Slots, h.Probe = Proto, d.Build, d.Node.Name, d.Node.Dir, Key(d.HostID), d.Node.Slots, true
	err = l.s.json(frameHello, h)
	var n hello
	if rerr := l.next(frameHello, &n); rerr != nil { // it says why, the write does not
		err = rerr
	}
	if err == nil && n.Proto != Proto {
		err = protoRefusal(n, d)
	}
	if err != nil {
		var r refusal
		if !errors.As(err, &r) {
			err = l.why(err)
		}
		l.close()
		return nil, State{}, err
	}
	return l, State{Build: n.Build, OS: n.OS, Arch: n.Arch, Cores: n.Cores, Most: n.Most, Free: n.Free, Report: n.Report, Mine: n.Mine, Took: time.Since(start)}, nil
}

// Check asks the node for its state and its report.
func Check(ctx context.Context, d Deps) (State, error) {
	l, st, err := probe(ctx, d, hello{Check: true})
	if err == nil {
		l.close()
	}
	return st, err
}

// OwnCopies asks the node for this host's copies there, removed first if
// remove.
func OwnCopies(ctx context.Context, d Deps, remove bool) (Copies, error) {
	h := hello{Copies: "list"}
	if remove {
		h.Copies = "remove"
	}
	l, st, err := probe(ctx, d, h)
	if err != nil {
		return Copies{}, err
	}
	l.close()
	if st.Mine == nil {
		return Copies{}, errors.New(d.Node.Name + ": an older agentbus that does not list its copies")
	}
	return *st.Mine, nil
}
