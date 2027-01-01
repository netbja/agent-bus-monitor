package external

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func allowed(t *testing.T, names ...string) (Book, []Pass) {
	t.Helper()
	b := Book{Version: version, Port: 6390}
	var out []Pass
	for _, n := range names {
		next, p, err := b.Allow(n, []string{"demo"}, TakePart, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		b, out = next, append(out, p)
	}
	return b, out
}

// handshake is what each side says of a connection between the two.
func handshake(t *testing.T, s, c *tls.Config) (server, client error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 1)
	go func() {
		n, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer n.Close()
		x := tls.Server(n, s)
		if err = x.Handshake(); err == nil {
			_, err = x.Write([]byte("x"))
		}
		done <- err
	}()
	n, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	x := tls.Client(n, c)
	if client = x.Handshake(); client == nil {
		_, client = io.ReadFull(x, make([]byte, 1)) // in TLS 1.3 a refusal comes after the client's handshake
	}
	n.Close()
	return <-done, client
}

func TestEachSideWantsTheOthersKey(t *testing.T) {
	book, passes := allowed(t, "timon", "kimi")
	other, strangers := allowed(t, "timon")
	serve := func(b Book) *tls.Config {
		c, err := b.Server(func(k ed25519.PublicKey) bool { _, ok := b.Of(k); return ok })
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	dial := func(p Pass) *tls.Config {
		c, err := p.Client()
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if s, c := handshake(t, serve(book), dial(passes[0])); s != nil || c != nil {
		t.Errorf("an allowed agent: %v, %v", s, c)
	}
	mixed := strangers[0]
	mixed.Broker = passes[0].Broker
	if s, c := handshake(t, serve(book), dial(mixed)); !errors.Is(s, ErrNotAllowed) || c == nil {
		t.Errorf("another key: %v, %v", s, c)
	}
	if s, c := handshake(t, serve(other), dial(passes[0])); s == nil || !errors.Is(c, ErrImpostor) {
		t.Errorf("another broker: %v, %v", s, c)
	}
	gone, was := book.Remove("timon")
	if s, _ := handshake(t, serve(gone), dial(passes[0])); !was || !errors.Is(s, ErrNotAllowed) {
		t.Errorf("a removed agent: %v, %v", was, s)
	}
	if s, c := handshake(t, serve(gone), dial(passes[1])); s != nil || c != nil {
		t.Errorf("the one that stays: %v, %v", s, c)
	}
	old := dial(passes[0])
	old.MinVersion, old.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	if s, _ := handshake(t, serve(book), old); s == nil {
		t.Error("TLS 1.2 was taken")
	}
	bare := dial(passes[0])
	bare.Certificates = nil
	if s, _ := handshake(t, serve(book), bare); s == nil {
		t.Error("no key was taken")
	}
}

func TestAllowAgainMakesAnotherKey(t *testing.T) {
	book, p := allowed(t, "timon", "timon")
	if len(book.Agents) != 1 || p[0].Key.Equal(p[1].Key) || !p[0].Broker.Equal(p[1].Broker) {
		t.Errorf("%d agents", len(book.Agents))
	}
	if _, ok := book.Of(p[0].Key.Public().(ed25519.PublicKey)); ok {
		t.Error("the former key is still allowed")
	}
}

func TestTheFilesArePrivate(t *testing.T) {
	dir := t.TempDir()
	if b, err := ReadBook(BookPath(dir)); err != nil || len(b.Agents) != 0 {
		t.Errorf("no file: %+v %v", b, err)
	}
	if _, err := ReadPass(PassPath(dir, "timon")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no pass: %v", err)
	}
	book, p := allowed(t, "timon")
	path := PassPath(dir, "timon")
	if err := errors.Join(book.Write(BookPath(dir)), p[0].Write(path)); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{BookPath(dir), path} {
		if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, st.Mode(), err)
		}
	}
	if got, err := ReadPass(path); err != nil || !got.Key.Equal(p[0].Key) {
		t.Errorf("read back: %v", err)
	}
	if got, err := ReadBook(BookPath(dir)); err != nil || len(got.Agents) != 1 || !got.Key.Equal(book.Key) {
		t.Errorf("read back: %v", err)
	}
	os.Chmod(path, 0o644)
	if _, err := ReadPass(path); err == nil {
		t.Error("a pass that others read was taken")
	}
	bad := filepath.Join(dir, "bad.json")
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	book.Agents[0].Key = ed25519.PublicKey(other[:5])
	book.Write(bad)
	if _, err := ReadBook(bad); err == nil {
		t.Error("a book with half a key was taken: an unreadable one must allow nobody")
	}
}
