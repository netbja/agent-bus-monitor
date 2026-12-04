package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
)

// An agent's code-intel install ask (code-intel §10, step 3b; security F1 on
// code-intel-3b): the person's yes must go to what busmon itself can check.
// busmon recomputes the question id from its own embedded pins and the
// question's target (host, platform, directory); a mismatch refuses the yes,
// and the ask page draws the binaries from busmon's pins, never from the
// context the asking agent wrote.

// installView is busmon's own text for install question q of project: the
// target and each binary of busmon's pins. An error when q has no target,
// the pins cannot be read, or the question id is not the one those pins
// give: the yes is then refused.
func installView(project string, q bus.AskQuestion, pins func() (codeintel.Pins, error)) (string, error) {
	t := q.Install
	if t == nil {
		return "", errors.New("this install ask names no target, so busmon cannot check it: answer No; the person can run agentbus code-intel install in their own shell")
	}
	if pins == nil {
		pins = codeintel.LoadPins
	}
	p, err := pins()
	if err != nil {
		return "", fmt.Errorf("busmon cannot read its own pins (%v): answer No; the person can run agentbus code-intel install in their own shell", err)
	}
	in := codeintel.Install{Pins: p, Dir: t.Dir, Platform: t.Platform}
	if bus.InstallQID(project, t.Host, in.Digest()) != q.ID {
		return "", fmt.Errorf("this install is not the one busmon's release pins (pins %s): the asking agent runs other pins; answer No, the person can run agentbus code-intel install in their own shell", p.Version)
	}
	lines := []string{fmt.Sprintf("On %s (%s), into %s, as busmon's release pins them (pins %s), each built from its pinned source and kept only if its SHA-256 is the pin:",
		t.Host, t.Platform, t.Dir, p.Version)}
	for _, b := range p.Binaries {
		sum := b.SHA256[t.Platform]
		if sum == "" {
			sum = "(no pin for this platform: not installed)"
		}
		lines = append(lines, fmt.Sprintf("- %s %s: go install %s@%s (toolchain %s), sha256 %s", b.Name, b.Tag, b.Module, b.Tag, p.Toolchain, sum))
	}
	return strings.Join(lines, "\n"), nil
}

// withInstallViews is a with each install question's context replaced by
// busmon's own view, or by why its yes is refused.
func withInstallViews(project string, a bus.Ask, pins func() (codeintel.Pins, error)) bus.Ask {
	qs := make([]bus.AskQuestionState, len(a.Questions))
	copy(qs, a.Questions)
	for i, q := range qs {
		if !bus.InstallQuestion(q.ID) {
			continue
		}
		v, err := installView(project, q.AskQuestion, pins)
		if err != nil {
			v = GlyphWarn + " " + err.Error()
		}
		qs[i].Context = v
	}
	a.Questions = qs
	return a
}
