// Package external is the way in of the agents that agentbus did not start: what the
// person allowed (Book), the file each one connects with (Pass), and what such an agent
// may ask of a project (Check). The design is
// docs/superpowers/specs/2027-01-01-external-agents-design.md.
package external

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/internal/files"
)

// Right is what an external agent may do in its projects.
type Right string

const (
	Read     Right = "read"      // read them
	TakePart Right = "take part" // and write, as itself, what Check lets through
)

// Agent is one the person allowed.
type Agent struct {
	Name     string            `json:"name"`
	Projects []string          `json:"projects"`
	Right    Right             `json:"right"`
	Key      ed25519.PublicKey `json:"key"`
	Added    time.Time         `json:"added"`
}

// Book is what the broker keeps: who is allowed, its own key, and its port on
// 127.0.0.1, 0 until the first one is allowed.
type Book struct {
	Version int                `json:"version"`
	Port    int                `json:"port,omitempty"`
	Key     ed25519.PrivateKey `json:"key,omitempty"`
	Agents  []Agent            `json:"agents"`
}

// Pass is the file an agent connects with. Whoever reads it can speak as that agent.
type Pass struct {
	Version int    `json:"version"`
	Agent   string `json:"agent"`
	// Projects are those it was made for. The broker decides, this only tells.
	Projects []string           `json:"projects"`
	Address  string             `json:"address"`
	Broker   ed25519.PublicKey  `json:"broker"`
	Key      ed25519.PrivateKey `json:"key"`
}

const version = 1

// BookPath is the Book of the broker of dir.
func BookPath(dir string) string { return filepath.Join(dir, "externals.json") }

// PassPath is where agent's pass is, under the person's configuration home.
func PassPath(configHome, agent string) string {
	return filepath.Join(configHome, "agentbus", "passes", agent+".json")
}

// ReadBook reads the Book at path; one that is not there allows nobody.
func ReadBook(path string) (Book, error) {
	b := Book{Version: version}
	err := readPrivate(path, &b)
	if errors.Is(err, fs.ErrNotExist) {
		return Book{Version: version}, nil
	}
	if err == nil {
		err = b.check()
	}
	if err != nil {
		return Book{}, fmt.Errorf("the external agents (%s): %w", path, err)
	}
	return b, nil
}

func (b Book) check() error {
	if b.Version != version {
		return fmt.Errorf("version %d, this build reads %d", b.Version, version)
	}
	if len(b.Agents) > 0 && (len(b.Key) != ed25519.PrivateKeySize || b.Port < 1 || b.Port > 65535) {
		return errors.New("no key or no port of the broker")
	}
	for i, a := range b.Agents {
		if a.Name == "" || len(a.Projects) == 0 || len(a.Key) != ed25519.PublicKeySize || a.Right != Read && a.Right != TakePart {
			return fmt.Errorf("agent %d (%q) is not whole", i+1, a.Name)
		}
		for _, o := range b.Agents[:i] {
			if o.Name == a.Name || o.Key.Equal(a.Key) {
				return fmt.Errorf("%q is there twice", a.Name)
			}
		}
	}
	return nil
}

// Write writes b at path.
func (b Book) Write(path string) error { return writePrivate(path, b) }

// Of is the agent whose key it is.
func (b Book) Of(key ed25519.PublicKey) (Agent, bool) {
	i := slices.IndexFunc(b.Agents, func(a Agent) bool { return a.Key.Equal(key) })
	if i < 0 {
		return Agent{}, false
	}
	return b.Agents[i], true
}

// Allow is b with the agent allowed, in the place of one of its name, and its new pass.
// The broker's own key is made with the first; b.Port must be set.
func (b Book) Allow(name string, projects []string, right Right, now time.Time) (Book, Pass, error) {
	if len(b.Key) == 0 {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return b, Pass{}, err
		}
		b.Key = key
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return b, Pass{}, err
	}
	b.Agents = append(b.without(name), Agent{Name: name, Projects: slices.Clone(projects), Right: right, Key: pub, Added: now.UTC().Truncate(time.Second)})
	if err := b.check(); err != nil {
		return b, Pass{}, err
	}
	return b, Pass{Version: version, Agent: name, Projects: slices.Clone(projects), Address: fmt.Sprintf("127.0.0.1:%d", b.Port), Broker: b.Key.Public().(ed25519.PublicKey), Key: key}, nil
}

// Remove is b without the agent, and whether it was there.
func (b Book) Remove(name string) (Book, bool) {
	left := b.without(name)
	gone := len(left) < len(b.Agents)
	b.Agents = left
	return b, gone
}

func (b Book) without(name string) []Agent {
	return slices.DeleteFunc(slices.Clone(b.Agents), func(a Agent) bool { return a.Name == name })
}

// ReadPass reads the pass at path; fs.ErrNotExist when there is none.
func ReadPass(path string) (Pass, error) {
	var p Pass
	err := readPrivate(path, &p)
	if errors.Is(err, fs.ErrNotExist) {
		return Pass{}, err
	}
	if err == nil && (p.Version != version || p.Agent == "" || p.Address == "" || len(p.Broker) != ed25519.PublicKeySize || len(p.Key) != ed25519.PrivateKeySize) {
		err = errors.New("it is not whole, or not of this build's version")
	}
	if err != nil {
		return Pass{}, fmt.Errorf("the pass %s: %w", path, err)
	}
	return p, nil
}

// Write writes p at path.
func (p Pass) Write(path string) error { return writePrivate(path, p) }

func writePrivate(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return files.WriteAtomic(path, append(b, '\n'))
}

// maxFile bounds a Book or a Pass.
const maxFile = 1 << 20

func readPrivate(path string, v any) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe there must not hold us
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("open to other users (mode %04o): chmod 600 it", st.Mode().Perm())
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return err
	}
	if len(b) > maxFile {
		return errors.New("too large")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

// envelope is key in a certificate, which TLS asks for. Nobody reads anything else in it:
// each side compares the key with the one it knows.
func envelope(key ed25519.PrivateKey) (tls.Certificate, error) {
	t := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "agentbus"},
		NotBefore: time.Unix(0, 0), NotAfter: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// KeyOf is the key the other side proved it has, nil for none.
func KeyOf(s tls.ConnectionState) ed25519.PublicKey {
	if len(s.PeerCertificates) == 0 {
		return nil
	}
	key, _ := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	return key
}

// ErrNotAllowed ends a handshake with a key that no allowed agent has.
var ErrNotAllowed = errors.New("not the key of an allowed agent")

// Server is the broker's side of TLS: known says whether an allowed agent has the key.
func (b Book) Server(known func(ed25519.PublicKey) bool) (*tls.Config, error) {
	own, err := envelope(b.Key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{own}, ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if key := KeyOf(s); key == nil || !known(key) {
				return ErrNotAllowed
			}
			return nil
		},
	}, nil
}

// ErrImpostor is another program at the pass's address.
var ErrImpostor = errors.New("another program answers there, not the broker this pass is for")

// Client is the agent's side of TLS.
func (p Pass) Client() (*tls.Config, error) {
	own, err := envelope(p.Key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{own},
		InsecureSkipVerify: true, // no authority signs these: VerifyConnection compares the key
		VerifyConnection: func(s tls.ConnectionState) error {
			if key := KeyOf(s); key == nil || !p.Broker.Equal(key) {
				return ErrImpostor
			}
			return nil
		},
	}, nil
}
