package economy

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// PipeNames are what can follow an agentbus verb's pipe by name (bus-ease
// §3), in the order they print; anything else is "other".
var PipeNames = []string{"grep", "cut", "head", "tail", "sed", "jq", "python3", "other"}

// BusCall is one shell call that runs agentbus: Bus when it names a verb
// other than run, Run when it names run, and what follows the pipe of each
// (After, RunAfter: PipeNames, sorted, each once). Like Class, it holds no
// word of the command line.
type BusCall struct {
	At              time.Time
	Bus, Run        bool
	After, RunAfter []string
	// NotRead: a Codex call whose log does not show every command line (a
	// variable, a stored function). It may run agentbus: counted, never guessed.
	NotRead bool
}

// PipesOf reads a shell call's command line: its agentbus calls, wherever
// they are (a list, a group, a substitution), and what each is piped to. The
// output of a group is that of the commands in it. A | in quotes, a comment
// or a heredoc is text. A line that is not valid shell gives what was read.
func PipesOf(command string) BusCall {
	c := &BusCall{}
	if strings.Contains(command, "agentbus") {
		(&shell{s: command, vars: map[string]string{}, out: c}).run(0)
		slices.Sort(c.After)
		slices.Sort(c.RunAfter)
	}
	return *c
}

// verbs are the kinds of agentbus call whose output reaches a point.
type verbs struct{ bus, run bool }

func (v *verbs) add(o verbs) { v.bus, v.run = v.bus || o.bus, v.run || o.run }

// frame is an open group: all is what it has output so far, cur the
// current command's, close the word that ends it.
type frame struct {
	close    string
	all, cur verbs
}

type shell struct {
	s     string
	i     int
	vars  map[string]string // NAME=value seen in the call: P="agentbus -p x"; $P board
	docs  []heredoc         // opened on this line, their text after it
	out   *BusCall
	stack []frame
	words []string
	// piped waits for the command after a |: its name is what follows.
	piped verbs
}

type heredoc struct {
	end  string
	tabs bool
}

var (
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	variable   = regexp.MustCompile(`^\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})$`)
	number     = regexp.MustCompile(`^[0-9.]+[smhd]?$`)
	groups     = map[string]string{"{": "}", "if": "fi", "while": "done", "until": "done", "for": "done", "select": "done", "case": "esac"}
	between    = set("then", "do", "else", "elif", "!", "time")
	// wrappers run the command that follows their own options.
	wrappers    = set("env", "command", "exec", "nohup", "nice", "timeout", "stdbuf", "sudo", "xargs", "export")
	rtkWrappers = set("bypass", "proxy", "run", "err", "summary", "test")
)

// run reads commands to end (')' for a substitution, 0 for the whole text).
func (p *shell) run(end byte) {
	saved := *p
	p.stack, p.words, p.piped = []frame{{}}, nil, verbs{}
	defer func() { p.stack, p.words, p.piped = saved.stack, saved.words, saved.piped }()
	defer p.next(false)
	for p.i < len(p.s) {
		switch c := p.s[p.i]; {
		case c == ' ' || c == '\t' || c == '\r':
			p.i++
		case strings.HasPrefix(p.s[p.i:], "\\\n"):
			p.i += 2
		case c == '\n':
			p.i++
			p.skipDocs()
			if len(p.words) > 0 || p.piped == (verbs{}) { // after a | the command may start on the next line
				p.next(false)
			}
		case c == '#':
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		case c == ';':
			p.i++
			p.next(false)
		case c == '&':
			p.i++
			if p.i < len(p.s) && p.s[p.i] == '>' { // &> f
				p.redirect()
				continue
			}
			p.next(false)
		case c == '|':
			p.i++
			if p.i < len(p.s) && p.s[p.i] == '|' {
				p.i++
				p.next(false)
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == '&' {
				p.i++
			}
			p.next(true)
		case c == '(':
			p.i++
			if p.i < len(p.s) && p.s[p.i] == '(' {
				p.arithmetic()
				continue
			}
			p.push(")")
		case c == ')':
			p.i++
			if p.top().close == ")" {
				p.pop()
				continue
			}
			if end == ')' && p.top().close != "esac" {
				return
			}
			p.words = nil // a case pattern
			p.next(false)
		case c == '<' || c == '>':
			p.redirect()
		default:
			w, quoted := p.word()
			if !quoted && len(p.words) == 0 && p.keyword(w) {
				continue
			}
			if !quoted && number.MatchString(w) && p.i < len(p.s) && (p.s[p.i] == '<' || p.s[p.i] == '>') {
				continue // 2>
			}
			p.words = append(p.words, w)
		}
	}
}

func (p *shell) top() *frame { return &p.stack[len(p.stack)-1] }

func (p *shell) push(close string) {
	p.command()
	p.stack = append(p.stack, frame{close: close})
}

// pop closes the group: what its commands output is the group's output.
func (p *shell) pop() {
	p.next(false)
	v := p.top().all
	p.stack = p.stack[:len(p.stack)-1]
	p.top().cur.add(v)
}

// keyword handles a word of the shell's own where a command may start.
func (p *shell) keyword(w string) bool {
	if end, ok := groups[w]; ok {
		if w != "{" {
			p.follow("other")
		}
		p.push(end)
		if w == "for" || w == "select" || w == "case" { // its own words are no command
			p.words = []string{w}
		}
		return true
	}
	if between[w] {
		return true
	}
	if len(p.stack) > 1 && p.top().close == w {
		p.pop()
		return true
	}
	return false
}

// next ends a command: at a pipe, its output goes to what follows.
func (p *shell) next(pipe bool) {
	p.command()
	p.follow("other") // a pipe to nothing this reader names
	f := p.top()
	if pipe {
		p.piped, f.cur = f.cur, verbs{}
		return
	}
	f.all.add(f.cur)
	f.cur = verbs{}
}

// follow gives the name after a pipe to the calls piped into it.
func (p *shell) follow(name string) {
	add := func(list *[]string) {
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	if p.piped.bus {
		add(&p.out.After)
	}
	if p.piped.run {
		add(&p.out.RunAfter)
	}
	p.piped = verbs{}
}

// command reads the simple command in words.
func (p *shell) command() {
	w := p.words
	p.words = nil
	if len(w) == 0 {
		return
	}
	w = p.program(w)
	if len(w) == 0 { // assignments alone
		return
	}
	name := path.Base(w[0])
	if p.piped != (verbs{}) {
		after := "other"
		if slices.Contains(PipeNames, name) {
			after = name
		}
		p.follow(after)
	}
	if name != "agentbus" {
		return
	}
	v := verbs{bus: true}
	for _, x := range w[1:] {
		if agentbusVerbs[x] {
			v = verbs{bus: x != "run", run: x == "run"}
			break
		}
	}
	p.out.Bus, p.out.Run = p.out.Bus || v.bus, p.out.Run || v.run
	p.top().cur.add(v)
}

// program is the command after its assignments and wrappers, a variable the
// call set replaced by its value.
func (p *shell) program(w []string) []string {
	for range 8 { // a variable may name itself
		for len(w) > 0 && assignment.MatchString(w[0]) {
			name, value, _ := strings.Cut(w[0], "=")
			p.vars[name] = value
			w = w[1:]
		}
		if len(w) == 0 {
			return nil
		}
		if m := variable.FindStringSubmatch(w[0]); m != nil {
			value, ok := p.vars[m[1]+m[2]]
			if !ok {
				return w
			}
			w = append(strings.Fields(value), w[1:]...)
			continue
		}
		switch name := path.Base(w[0]); {
		case name == "rtk":
			w = w[1:]
			if len(w) > 0 && rtkWrappers[w[0]] {
				w = w[1:]
			}
		case wrappers[name]:
			w = w[1:]
			for len(w) > 0 && (strings.HasPrefix(w[0], "-") || number.MatchString(w[0])) {
				if w[0] == "-u" || w[0] == "-I" { // takes a word
					w = w[1:]
				}
				w = w[min(1, len(w)):]
			}
		default:
			return w
		}
	}
	return w
}

// word reads one word, its quotes removed; quoted when it had any. A
// substitution in it is read as commands of its own.
func (p *shell) word() (text string, quoted bool) {
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case strings.IndexByte(" \t\r\n;&|()<>", c) >= 0:
			if c == '(' && strings.HasSuffix(b.String(), "=") { // NAME=( … ): a list of words
				p.i++
				for p.i < len(p.s) && p.s[p.i] != ')' {
					at := p.i
					if p.word(); p.i == at { // a space
						p.i++
					}
				}
				p.i = min(p.i+1, len(p.s))
				continue
			}
			return b.String(), quoted
		case c == '\'':
			quoted = true
			ansi := strings.HasSuffix(b.String(), "$")
			for p.i++; p.i < len(p.s) && p.s[p.i] != '\''; p.i++ {
				if ansi && p.s[p.i] == '\\' && p.i+1 < len(p.s) {
					p.i++
				}
				b.WriteByte(p.s[p.i])
			}
			p.i = min(p.i+1, len(p.s))
		case c == '"':
			quoted = true
			for p.i++; p.i < len(p.s) && p.s[p.i] != '"'; {
				p.char(&b)
			}
			p.i = min(p.i+1, len(p.s))
		default:
			p.char(&b)
		}
	}
	return b.String(), quoted
}

// char reads what means the same in double quotes and out of them.
func (p *shell) char(b *strings.Builder) {
	rest := p.s[p.i:]
	switch {
	case rest[0] == '\\':
		if len(rest) > 1 && rest[1] != '\n' {
			b.WriteByte(rest[1])
		}
		p.i = min(p.i+2, len(p.s))
	case strings.HasPrefix(rest, "$(("):
		p.i += 2
		p.arithmetic()
	case strings.HasPrefix(rest, "$("):
		p.i += 2
		p.run(')')
		b.WriteString("$()")
	case strings.HasPrefix(rest, "${"):
		n := strings.IndexByte(rest, '}') + 1
		if n == 0 {
			n = len(rest)
		}
		b.WriteString(rest[:n])
		p.i += n
	case rest[0] == '`':
		n := 1
		for n < len(rest) && rest[n] != '`' {
			if rest[n] == '\\' {
				n++
			}
			n++
		}
		n = min(n, len(rest))
		(&shell{s: rest[1:n], vars: p.vars, out: p.out}).run(0)
		b.WriteString("$()")
		p.i += min(n+1, len(rest))
	default:
		b.WriteByte(rest[0])
		p.i++
	}
}

// arithmetic skips (( … )), from its second parenthesis.
func (p *shell) arithmetic() {
	for depth := 1; p.i < len(p.s) && depth > 0; p.i++ {
		switch p.s[p.i] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
}

// redirect reads a redirection and its target; <( and >( are commands.
func (p *shell) redirect() {
	c := p.s[p.i]
	rest := p.s[p.i:]
	switch {
	case strings.HasPrefix(rest, "<(") || strings.HasPrefix(rest, ">("):
		p.i += 2
		p.run(')')
		p.words = append(p.words, "$()")
		return
	case strings.HasPrefix(rest, "<<<"):
		p.i += 3
	case strings.HasPrefix(rest, "<<"):
		p.i += 2
		tabs := p.i < len(p.s) && p.s[p.i] == '-'
		if tabs {
			p.i++
		}
		p.blanks()
		end, _ := p.word()
		p.docs = append(p.docs, heredoc{end: end, tabs: tabs})
		return
	default:
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '>' || p.s[p.i] == '&' || c == '>' && p.s[p.i] == '|') {
			p.i++
		}
	}
	p.blanks()
	p.word()
}

func (p *shell) blanks() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

// skipDocs skips the text of the heredocs the ended line opened.
func (p *shell) skipDocs() {
	for _, d := range p.docs {
		for p.i < len(p.s) {
			line, _, _ := strings.Cut(p.s[p.i:], "\n")
			p.i = min(p.i+len(line)+1, len(p.s))
			if d.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == d.end {
				break
			}
		}
	}
	p.docs = nil
}
