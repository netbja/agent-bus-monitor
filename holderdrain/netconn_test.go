//go:build linux

package holderdrain

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A /proc/<pid>/net/tcp line: an established peer of one of the pid's own
// socket inodes is listed; another state or another inode is not.
func TestParseProcNet(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1F90 0100007F:0FA0 01 00000000:00000000 00:00000000 00000000  1000        0 111 1 0 20 4 30 10 -1
   1: 0100007F:1F91 0100007F:0FA1 0A 00000000:00000000 00:00000000 00000000  1000        0 112 1 0 20 4 30 10 -1
   2: 0100007F:1F92 0A0B0C0D:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 999 1 0 20 4 30 10 -1
`
	got := parseProcNet(tcp, map[uint64]bool{111: true, 112: true})
	if len(got) != 1 || got[0] != netip.MustParseAddrPort("127.0.0.1:4000") {
		t.Fatalf("got %v, want the one established peer 127.0.0.1:4000", got)
	}
	// tcp6: ::1 and an IPv4-mapped peer, compared as its IPv4 address.
	tcp6 := `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:1F90 00000000000000000000000001000000:0FA0 01 00000000:00000000 00:00000000 00000000  1000        0 211 1 0 20 4 30 10 -1
   1: 0000000000000000FFFF00000100007F:1F90 0000000000000000FFFF00000100007F:0FA0 01 00000000:00000000 00:00000000 00000000  1000        0 212 1 0 20 4 30 10 -1
`
	got = parseProcNet(tcp6, map[uint64]bool{211: true, 212: true})
	if len(got) != 2 || got[0] != netip.MustParseAddrPort("[::1]:4000") || got[1] != netip.MustParseAddrPort("127.0.0.1:4000") {
		t.Fatalf("tcp6 got %v, want [::1]:4000 and 127.0.0.1:4000", got)
	}
}

// The pid tree: the process and every descendant, from a ppid table.
func TestDescendants(t *testing.T) {
	ppid := map[int]int{10: 1, 11: 10, 12: 11, 13: 10, 20: 1}
	got := descendants(10, ppid)
	if fmt.Sprint(got) != "[10 11 13 12]" {
		t.Fatalf("got %v", got)
	}
}

// listener returns a local TCP listener that accepts and holds connections.
func listener(t *testing.T) (net.Listener, netip.AddrPort) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	return l, netip.MustParseAddrPort(l.Addr().String())
}

// start runs a shell script and waits until its tree holds a connection.
func start(t *testing.T, script string) int {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // its own group: the cleanup stops this tree only
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); cmd.Wait() })
	return cmd.Process.Pid
}

func waitHeld(t *testing.T, pid int, broker []netip.AddrPort) (bool, string) {
	t.Helper()
	var held bool
	var why string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if held, why = netHeld(pid, broker); held {
			break
		}
	}
	return held, why
}

// An established connection from the process, or from a descendant, to any
// peer, loopback included, holds the agent; one only to the broker's own
// address does not; an unreadable process holds (holder-drain-auto §7
// fact 5).
func TestNetHeld(t *testing.T) {
	_, peer := listener(t)
	_, broker := listener(t)
	dial := func(a netip.AddrPort) string {
		return fmt.Sprintf("exec 3<>/dev/tcp/%s/%d; sleep 30", a.Addr(), a.Port())
	}

	pid := start(t, dial(peer))
	if held, why := waitHeld(t, pid, nil); !held || !strings.Contains(why, peer.String()) {
		t.Errorf("own connection to a loopback peer: held %v %q", held, why)
	}

	child := start(t, "bash -c '"+dial(peer)+"' & wait")
	if held, _ := waitHeld(t, child, nil); !held {
		t.Error("a descendant's connection does not hold")
	}

	toBroker := start(t, dial(broker))
	time.Sleep(300 * time.Millisecond) // let the connection establish
	if held, why := netHeld(toBroker, []netip.AddrPort{broker}); held {
		t.Errorf("a connection only to the broker held: %q", why)
	}
	if held, _ := waitHeld(t, toBroker, nil); !held {
		t.Error("the same connection, with no broker exception, does not hold (the test proves nothing)")
	}

	idle := start(t, "sleep 30")
	if held, why := netHeld(idle, nil); held {
		t.Errorf("no connection held: %q", why)
	}

	if held, why := netHeld(1<<30, nil); !held || why == "" {
		t.Errorf("a process that does not exist: held %v %q", held, why)
	}
	if os.Geteuid() != 0 { // init is listed, but its fds are not readable by another user
		if held, why := netHeld(1, nil); !held || !strings.Contains(why, "cannot be read") {
			t.Errorf("a process whose fds cannot be read: held %v %q", held, why)
		}
	}
}

// A descendant whose name holds ") 1 (" is still found (it stays that
// process: "; true" keeps bash from exec'ing sleep): its stat line is
// read past the last parenthesis, where the comm ends.
func TestNetHeldOddName(t *testing.T) {
	_, peer := listener(t)
	link := filepath.Join(t.TempDir(), "b) 1 (")
	if err := os.Symlink("/usr/bin/bash", link); err != nil {
		t.Skip(err)
	}
	pid := start(t, fmt.Sprintf("'%s' -c 'exec 3<>/dev/tcp/%s/%d; sleep 30; true' & wait", link, peer.Addr(), peer.Port()))
	if held, why := waitHeld(t, pid, nil); !held {
		t.Errorf("a descendant named \"b) 1 (\" was not found: %q", why)
	}
}
