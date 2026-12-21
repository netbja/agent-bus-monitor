package busmon

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Round 3, PR 10: the sound picker (plan §3 C15; §5 "PR 10"). One row per
// event with a sound file (decision, prompt); its picker lists "Silent" then
// the sounds in three groups, Done, Request and Soft.

// soundRows are the embedded sounds the picker lists (internal/sound/sounds).
var soundRows = []string{"done", "done2", "request", "request2", "request3", "request4", "soft", "soft2"}

// openPicker launches busmon, opens Settings (C) and the decision sound's
// picker (its group, a click on its row, then Enter).
func openPicker(t *testing.T, w *World) *Screen {
	t.Helper()
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	s.Press("C")
	s.WaitText(5*time.Second, "Settings")
	for range 12 { // walk the groups (the focus starts on them) to the sound rows' group
		if strings.Contains(s.Text(), "Sound: a decision for you") {
			break
		}
		s.Press(KeyDown)
		s.Settle(150*time.Millisecond, time.Second)
	}
	s.WaitText(5*time.Second, "Sound: a decision for you")
	x, y, _ := s.Find("Sound: a decision for you")
	s.Click(x, y)
	s.Press(KeyEnter)
	s.WaitText(5*time.Second, "Silent")
	return s
}

// modalBox is the picker's frame: the row and span of its top border.
func modalBox(s *Screen) (left, right, top int, ok bool) {
	_, sy, found := s.Find("Silent")
	if !found {
		return 0, 0, 0, false
	}
	for y := sy - 1; y >= 0; y-- {
		l := []rune(s.Line(y))
		for x, r := range l {
			if r != '╭' {
				continue
			}
			for x2 := x + 1; x2 < len(l); x2++ {
				if l[x2] == '╮' {
					return x, x2, y, true
				}
			}
		}
	}
	return 0, 0, 0, false
}

// configValue is sound.file.decision as config.toml holds it ("" unset).
func configValue(w *World) string {
	b, _ := os.ReadFile(w.path("config/agentbus/config.toml"))
	m := regexp.MustCompile(`(?m)^\s*(?:file\.)?decision\s*=\s*"?([^"\n]*)"?`).FindStringSubmatch(string(b))
	if m == nil {
		return ""
	}
	return m[1]
}

func soundWorld(t *testing.T) *World {
	w := NewWorld(t, forPR(t, "pr10"))
	w.Set("sound.mode", `"player"`)
	w.Set("sound.file.decision", `"request2"`)
	return w
}

// TestPR10ModalShape: the modal is 65-75 columns wide; its groups are Done,
// Request and Soft in that order, Silent first; each description once; the
// configured sound has the green ✓ and each event's default its mark.
func TestPR10ModalShape(t *testing.T) {
	w := soundWorld(t)
	s := openPicker(t, w)
	l, r, _, ok := modalBox(s)
	if !ok {
		t.Fatalf("no modal frame around the picker:\n%s", s.Text())
	}
	if wd := r - l + 1; wd < 65 || wd > 75 {
		t.Errorf("the modal is %d columns wide, want 65-75", wd)
	}
	text := s.Text()
	_, ySilent, _ := s.Find("Silent")
	_, yDone, okD := s.Find("Done")
	_, yReq, okR := s.Find("Request")
	_, ySoft, okS := s.Find("Soft")
	if !okD || !okR || !okS || !(ySilent < yDone && yDone < yReq && yReq < ySoft) {
		t.Errorf("want Silent, then Done, Request, Soft in that order (rows %d %d %d %d)", ySilent, yDone, yReq, ySoft)
	}
	for _, line := range strings.Split(text, "\n") {
		if d := strings.TrimSpace(line); len(d) > 30 && strings.Count(text, d) > 1 {
			t.Errorf("a description is repeated: %q", d)
			break
		}
	}
	x, y, ok := s.Find("request2")
	if !ok || !strings.Contains(s.Line(y), "✓") {
		t.Fatalf("the configured sound request2 has no ✓: %q", s.Line(y))
	}
	i := strings.Index(s.Line(y), "✓")
	if h := Hue(s.Fg(cellCol(s.Line(y), i), y)); h != "green" {
		t.Errorf("the configured ✓ is %s, want green", h)
	}
	_ = x
	if !strings.Contains(text, "default") {
		t.Errorf("no row carries the event's \"default\" mark")
	}
}

// TestPR10FilterAndSelection: / filters instantly; a click selects a row;
// the wheel moves the selection; the previewed row is drawn blue.
func TestPR10FilterAndSelection(t *testing.T) {
	w := soundWorld(t)
	s := openPicker(t, w)
	s.Type("/")
	s.Type("soft")
	if strings.Contains(s.Text(), "request3") || !strings.Contains(s.Text(), "soft2") {
		t.Errorf("/soft does not filter the list to the soft sounds:\n%s", s.Text())
	}
	s.Press(KeyEsc) // leave the filter
	s.WaitText(3*time.Second, "request3")
	x, y, _ := s.Find("done2")
	s.Click(x, y)
	sel := s.Bg(x, y)
	if Hue(sel) != "blue" {
		t.Errorf("the clicked row is not drawn as the blue selection (%v)", sel)
	}
	s.Wheel(x, y, true)
	time.Sleep(300 * time.Millisecond)
	if s.Bg(x, y) == sel {
		t.Errorf("the wheel did not move the selection off done2")
	}
}

// previewCalls are the recording player's calls so far.
func previewCalls(w *World) int { return len(w.SoundCalls()) }

// TestPR10PreviewDebounce: with auto-preview on, moving plays once, 200 ms
// after the last move; A turns it off and moving then plays nothing; Space
// replays the selected sound.
func TestPR10PreviewDebounce(t *testing.T) {
	w := soundWorld(t)
	s := openPicker(t, w)
	time.Sleep(500 * time.Millisecond)
	base := previewCalls(w)
	for range 3 {
		_, _ = s.pty.Write([]byte(KeyDown))
		time.Sleep(50 * time.Millisecond)
	}
	last := time.Now()
	time.Sleep(150 * time.Millisecond)
	if n := previewCalls(w); n != base {
		t.Errorf("a preview played %v after the last move: the debounce is 200 ms", time.Since(last))
	}
	time.Sleep(450 * time.Millisecond)
	if n := previewCalls(w) - base; n != 1 {
		t.Errorf("three quick moves played %d previews, want 1", n)
	}
	s.Press("A")
	base = previewCalls(w)
	s.Press(KeyDown, KeyDown)
	time.Sleep(600 * time.Millisecond)
	if n := previewCalls(w) - base; n != 0 {
		t.Errorf("auto-preview off, moving played %d previews", n)
	}
	s.Press(KeySpace)
	time.Sleep(400 * time.Millisecond)
	if n := previewCalls(w) - base; n != 1 {
		t.Errorf("Space played %d sounds, want 1", n)
	}
}

// TestPR10KeysWriteOrRestore: Esc writes nothing and restores the old
// value; D selects the event's default; Enter writes the selection and
// closes; Silent writes the silent value.
func TestPR10KeysWriteOrRestore(t *testing.T) {
	t.Run("esc", func(t *testing.T) {
		w := soundWorld(t)
		s := openPicker(t, w)
		s.Press(KeyDown, KeyDown)
		s.Press(KeyEsc)
		time.Sleep(500 * time.Millisecond)
		if strings.Contains(s.Text(), "Silent") {
			t.Errorf("Esc did not close the picker")
		}
		if v := configValue(w); v != "request2" {
			t.Errorf("after Esc config holds %q, want request2", v)
		}
	})
	t.Run("enter", func(t *testing.T) {
		w := soundWorld(t)
		s := openPicker(t, w)
		x, y, _ := s.Find("soft2")
		s.Click(x, y)
		s.Press(KeyEnter)
		if !s.WaitFor(3*time.Second, func(text string) bool { return !strings.Contains(text, "Silent") }) {
			t.Errorf("Enter did not close the picker")
		}
		if v := configValue(w); v != "soft2" {
			t.Errorf("Enter wrote %q, want soft2", v)
		}
	})
	t.Run("default", func(t *testing.T) {
		w := soundWorld(t)
		s := openPicker(t, w)
		s.Press("D")
		_, y, ok := s.Find("default")
		if !ok {
			t.Fatal("no default mark")
		}
		_, sy, _ := s.Find("Silent")
		if Hue(s.Bg(2, y)) != "blue" && s.Bg(2, y) == s.Bg(2, sy) {
			t.Errorf("D did not select the row marked default")
		}
	})
	t.Run("silent", func(t *testing.T) {
		w := soundWorld(t)
		s := openPicker(t, w)
		x, y, _ := s.Find("Silent")
		s.Click(x, y)
		s.Press(KeyEnter)
		time.Sleep(500 * time.Millisecond)
		if v := strings.ToLower(configValue(w)); !strings.Contains(v, "silent") && v != "off" && v != "none" {
			t.Errorf("Silent wrote %q, not the silent value", v)
		}
	})
}
