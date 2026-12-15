package main

// The shell's view cache (busmon Charm spec, "Caching"): rendered markdown
// by (message id, width, palette), so a redraw that changes no data (a fade
// frame, a key that only moves a selection) renders no markdown. Reader pages
// carry their own build stamp (tea_reader.go). Filled on the update path
// only: View reads the rows refresh built.

type mdKey struct {
	id    string
	width int
	pal   Palette
}

type viewCache struct {
	md     map[mdKey][]Line
	builds int // reader page bodies built
	// The last frame View drew and the model's rev then (busmon-kanban
	// §7.2): reused only after a motion that kept the hovered target.
	frame    string
	frameRev int
	framed   bool
	renders  int // frames rendered
	// The base under the window (compose-input-latency §4 A): drawn at
	// baseGen, kept for a field edit, which draws the top over a copy.
	base      *grid
	baseGen   int
	baseTop   bool // the top goes over it (not the too-small or the idle view)
	bases     int  // bases drawn
	refreshes int  // refresh runs (§7: R1 is held by this count)
}

func newViewCache() *viewCache { return &viewCache{md: map[mdKey][]Line{}} }

// markdown is src rendered at width for the message id, from the cache when
// it is there. A message's text never changes under its id.
func (c *viewCache) markdown(id, src string, width int) []Line {
	k := mdKey{id, width, th.Palette()}
	if ls, ok := c.md[k]; ok {
		return ls
	}
	ls := renderMarkdown(src, width)
	c.md[k] = ls
	return ls
}

// frame is the screen: the cached one when the last message was a motion
// that kept the hovered target and nothing ran since it was drawn, else a
// fresh render, kept for the next such motion.
func (m Model) frame() string {
	c := m.cache
	if c != nil && m.reuse && c.framed && c.frameRev == m.rev {
		return c.frame
	}
	f := m.frameGrid().render(m.paint)
	if c != nil {
		c.frame, c.frameRev, c.framed = f, m.rev, true
		c.renders++
	}
	return f
}

// frameGrid is the screen for View: after a field edit, the base drawn at
// this baseGen with the top over a copy of it; else a fresh base, kept, and
// the top. The same cells as grid's (compose-input-latency §6).
func (m Model) frameGrid() *grid {
	c := m.cache
	if c != nil && m.fieldEdited && c.base != nil && c.baseGen == m.baseGen { // a resize bumps baseGen too
		g := c.base.clone()
		if c.baseTop {
			m.drawTop(g)
		}
		return g
	}
	g, top := m.baseGrid()
	if c != nil {
		c.base, c.baseGen, c.baseTop = g.clone(), m.baseGen, top
		c.bases++
	}
	if top {
		m.drawTop(g)
	}
	return g
}
