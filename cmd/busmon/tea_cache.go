package main

import "strings"

// The shell's view cache (busmon Charm spec, "Caching"): rendered markdown
// by (message id, width, palette), so a redraw that changes no data (a fade
// frame, a key that only moves a selection) renders no markdown. Reader pages
// carry their own build stamp (tea_reader.go). Filled on the update path
// only: View reads the rows refresh built.
//
// Bounded (chat-ui-v2 S3, T§12): the entries sit in buckets by the id's kind
// (its prefix before ':', "chat" for the chat's thread, none for a feed
// line), width and palette. A kind keeps its last two buckets (a resize: the
// last two widths), and a bucket the entries of its last two passes (the
// refresh count when it was asked): a thread rebuilt again drops the thread
// closed before it, while one shown and not rebuilt keeps its entries
// however many passes other kinds make.

type mdBucketKey struct {
	kind  string
	width int
	pal   Palette
}

type mdEntry struct {
	lines []Line
	pass  int // the pass that last asked for it
}

type mdBucket struct {
	entries map[string]mdEntry
	pass    int // the pass that last asked this bucket
	touched int // the cache's ask count then: the kind's least recent bucket goes first
}

// mdBucketsPerKind is how many buckets (widths, palettes) a kind keeps.
const mdBucketsPerKind = 2

type viewCache struct {
	md        map[mdBucketKey]*mdBucket
	mdAsks    int // markdown asks, the buckets' recency
	mdRenders int // markdown rendered (not served from the cache)
	builds    int // reader page bodies built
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

func newViewCache() *viewCache { return &viewCache{md: map[mdBucketKey]*mdBucket{}} }

// markdown is src rendered at width for the message id, from the cache when
// it is there. A message's text never changes under its id.
func (c *viewCache) markdown(id, src string, width int) []Line {
	kind, _, ok := strings.Cut(id, ":")
	if !ok {
		kind = ""
	}
	pass := c.refreshes
	k := mdBucketKey{kind, width, th.Palette()}
	c.mdAsks++
	b := c.md[k]
	if b == nil {
		b = &mdBucket{entries: map[string]mdEntry{}, pass: pass, touched: c.mdAsks}
		c.md[k] = b
		c.mdEvict(kind) // the new bucket is the most recent: never the one dropped
	}
	b.touched = c.mdAsks
	if pass != b.pass { // a new pass: what the last one did not ask goes
		for id, e := range b.entries {
			if e.pass < b.pass {
				delete(b.entries, id)
			}
		}
		b.pass = pass
	}
	if e, ok := b.entries[id]; ok {
		e.pass = pass
		b.entries[id] = e
		return e.lines
	}
	ls := renderMarkdown(src, width)
	c.mdRenders++
	b.entries[id] = mdEntry{lines: ls, pass: pass}
	return ls
}

// mdEvict drops kind's least recently asked buckets past mdBucketsPerKind.
func (c *viewCache) mdEvict(kind string) {
	for {
		var oldest mdBucketKey
		n, least := 0, -1
		for k, b := range c.md {
			if k.kind != kind {
				continue
			}
			n++
			if least < 0 || b.touched < least {
				oldest, least = k, b.touched
			}
		}
		if n <= mdBucketsPerKind {
			return
		}
		delete(c.md, oldest)
	}
}

// mdLen is the number of rendered messages held.
func (c *viewCache) mdLen() int {
	n := 0
	for _, b := range c.md {
		n += len(b.entries)
	}
	return n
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
