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

// An IPv6 connection, and an IPv4 peer of a dual-stack socket (seen in tcp6
// as ::ffff:a.b.c.d), hold; the latter's broker exception is its IPv4
// address (foureyes r1).
func TestNetHeldIPv6(t *testing.T) {
	l6, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback:", err)
	}
	t.Cleanup(func() { l6.Close() })
	go func() {
		for {
			c, err := l6.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	p6 := netip.MustParseAddrPort(l6.Addr().String())
	pid := start(t, fmt.Sprintf("exec 3<>/dev/tcp/::1/%d; sleep 30", p6.Port()))
	if held, why := waitHeld(t, pid, nil); !held || !strings.Contains(why, "[::1]") {
		t.Errorf("an IPv6 connection: held %v %q", held, why)
	}

	ds, err := net.Listen("tcp", "[::]:0") // dual stack: an IPv4 client lands on an AF_INET6 socket
	if err != nil {
		t.Skip("no dual-stack listener:", err)
	}
	t.Cleanup(func() { ds.Close() })
	go func() {
		for {
			c, err := ds.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
		}
	}()
	port := netip.MustParseAddrPort(ds.Addr().String()).Port()
	mapped := start(t, fmt.Sprintf("exec 3<>/dev/tcp/::ffff:127.0.0.1/%d; sleep 30", port))
	held, why := waitHeld(t, mapped, nil)
	if !held || !strings.Contains(why, fmt.Sprintf("127.0.0.1:%d", port)) {
		t.Fatalf("an IPv4-mapped peer: held %v %q, want it as 127.0.0.1:%d", held, why, port)
	}
	if held, why := netHeld(mapped, []netip.AddrPort{netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port)}); held {
		t.Errorf("the mapped peer is the broker's IPv4 address, still held: %q", why)
	}
}

// A fake /proc: a table, or the tree, that cannot be read holds (spec §10
// step 1: "/proc/<pid>/net/tcp or the fd list unreadable => held").
func TestNetHeldUnreadable(t *testing.T) {
	root := t.TempDir()
	old := procRoot
	t.Cleanup(func() { procRoot = old })
	procRoot = root
	pdir := filepath.Join(root, "123")
	for _, d := range []string{"fd", "net"} {
		if err := os.MkdirAll(filepath.Join(pdir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pdir, "stat"), []byte("123 (claude) S 1 123 123 0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[5]", filepath.Join(pdir, "fd", "3")); err != nil {
		t.Fatal(err)
	}
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	if err := os.WriteFile(filepath.Join(pdir, "net", "tcp"), []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
	if held, why := netHeld(123, nil); !held || !strings.Contains(why, "cannot be read") { // tcp6 missing
		t.Errorf("tcp6 unreadable: held %v %q", held, why)
	}
	if err := os.WriteFile(filepath.Join(pdir, "net", "tcp6"), []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
	if held, why := netHeld(123, nil); held {
		t.Errorf("both tables read, no connection: held %q (the fake proves nothing)", why)
	}
	procRoot = filepath.Join(root, "missing")
	if held, why := netHeld(123, nil); !held || !strings.Contains(why, "the process tree cannot be read") {
		t.Errorf("the tree unreadable: held %v %q", held, why)
	}
}

// A stat that cannot be read, other than a process gone since the listing,
// or that does not parse, makes the tree unreadable: held (reviewer-codex r1).
func TestNetHeldStatUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode 000 file")
	}
	root := t.TempDir()
	old := procRoot
	t.Cleanup(func() { procRoot = old })
	procRoot = root
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	mk := func(pid, stat string) {
		d := filepath.Join(root, pid)
		os.MkdirAll(filepath.Join(d, "fd"), 0o700)
		os.MkdirAll(filepath.Join(d, "net"), 0o700)
		os.WriteFile(filepath.Join(d, "net", "tcp"), []byte(head), 0o600)
		os.WriteFile(filepath.Join(d, "net", "tcp6"), []byte(head), 0o600)
		if stat != "" {
			os.WriteFile(filepath.Join(d, "stat"), []byte(stat), 0o600)
		}
	}
	mk("123", "123 (claude) S 1 123 123 0")
	mk("124", "") // gone since the listing: no stat, skipped
	if held, why := netHeld(123, nil); held {
		t.Fatalf("a process gone since the listing held: %q", why)
	}
	mk("125", "125 (helper) S 123 125 125 0")
	if err := os.Chmod(filepath.Join(root, "125", "stat"), 0); err != nil {
		t.Fatal(err)
	}
	if held, why := netHeld(123, nil); !held || !strings.Contains(why, "the process tree cannot be read") {
		t.Errorf("a stat that cannot be read: held %v %q", held, why)
	}
	os.Chmod(filepath.Join(root, "125", "stat"), 0o600)
	os.WriteFile(filepath.Join(root, "125", "stat"), []byte("125 no parenthesis"), 0o600)
	if held, why := netHeld(123, nil); !held || !strings.Contains(why, "the process tree cannot be read") {
		t.Errorf("a stat that does not parse: held %v %q", held, why)
	}
}

// An fd whose link cannot be read, other than one closed since the listing,
// hides what it is: held (reviewer-codex r2). A denied link: the fd folder
// listed but not searchable; a link that is not one: EINVAL.
func TestNetHeldFdLinkUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches a mode 0400 folder")
	}
	head := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	for _, c := range []struct {
		name string
		lay  func(fd string)
	}{
		{"denied", func(fd string) {
			os.Symlink("socket:[5]", filepath.Join(fd, "3"))
			os.Chmod(fd, 0o400)
		}},
		{"not a link", func(fd string) { os.WriteFile(filepath.Join(fd, "3"), nil, 0o600) }},
	} {
		root := t.TempDir()
		old := procRoot
		procRoot = root
		pdir := filepath.Join(root, "123")
		os.MkdirAll(filepath.Join(pdir, "fd"), 0o700)
		os.MkdirAll(filepath.Join(pdir, "net"), 0o700)
		os.WriteFile(filepath.Join(pdir, "stat"), []byte("123 (claude) S 1 123 123 0"), 0o600)
		os.WriteFile(filepath.Join(pdir, "net", "tcp"), []byte(head), 0o600)
		os.WriteFile(filepath.Join(pdir, "net", "tcp6"), []byte(head), 0o600)
		c.lay(filepath.Join(pdir, "fd"))
		held, why := netHeld(123, nil)
		os.Chmod(filepath.Join(pdir, "fd"), 0o700) // TempDir's cleanup
		procRoot = old
		if !held || !strings.Contains(why, "cannot be read") {
			t.Errorf("%s: held %v %q", c.name, held, why)
		}
	}
}

// An fd closed since the listing is skipped, not a hold: reading our own
// fd folder lists the folder's own fd, closed before its link is read.
func TestProcConnsSkipsAClosedFd(t *testing.T) {
	if _, err := procConns(os.Getpid()); err != nil {
		t.Fatalf("our own fds: %v", err)
	}
}
