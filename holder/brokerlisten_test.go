package holder

import "testing"

// holder-drain-ux: a redis-server or valkey-server in an agent's tree is
// named by the address its process title shows ("a test broker you can
// stop"). Only Redis's own title is read, exactly: an argv that was not
// rewritten (its words NUL-separated, a --requirepass among them) or any
// other shape gives nothing, so no argv leaves the holder.
func TestBrokerListen(t *testing.T) {
	for _, c := range []struct {
		comm, cmdline, want string
	}{
		{"redis-server", "redis-server unixsocket:/tmp/review-x/r.sock", "/tmp/review-x/r.sock"},
		{"redis-server", "/usr/bin/redis-server 127.0.0.1:6397\x00\x00\x00\x00", "127.0.0.1:6397"},
		{"redis-server", "redis-server *:6379", "*:6379"},
		{"valkey-server", "valkey-server unixsocket:/tmp/r/v.sock", "/tmp/r/v.sock"},
		{"redis-server", "redis-server 127.0.0.1:6380 [cluster]", "127.0.0.1:6380"},
		{"redis-server", "redis-server\x00--requirepass\x00secret", ""}, // a raw argv: NUL between words
		{"redis-server", "redis-server --requirepass secret", ""},
		{"redis-server", "redis-server unixsocket:/tmp/a\x00--requirepass\x00secret", ""}, // a NUL inside: no title, nothing read
		{"redis-server", "redis-server unixsocket:/tmp/a b.sock", ""},
		{"redis-server", "redis-server unixsocket:relative.sock", ""},
		{"redis-server", "redis-server host:99999999", ""},
		{"redis-server", "redis-server 127.0.0.1:99999", ""}, // no such port
		{"redis-server", "redis-server /etc/redis.conf", ""},
		{"python3", "redis-server unixsocket:/tmp/x.sock", ""}, // only a broker's own name is read
		{"redis-server", "", ""},
	} {
		if got := brokerListen(c.comm, []byte(c.cmdline)); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.comm, c.cmdline, got, c.want)
		}
	}
}

// The address crosses the holder's reply into termhost's Proc.
func TestProcsOfKeepsListen(t *testing.T) {
	if got := procsOf([]ProcInfo{{PID: 7, Command: "redis-server", Listen: "/tmp/x/r.sock"}}); len(got) != 1 || got[0].Listen != "/tmp/x/r.sock" {
		t.Fatalf("%+v", got)
	}
}
