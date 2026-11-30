package bus

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// codex-sandbox-network part 2 (design note §4): a broker dial a sandbox
// denies fails with EPERM (codex sandbox, probed) or EACCES; a refused or
// absent broker is no sandbox.
func TestSandboxRefusedClassifiesTheDial(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root connects to a socket of mode 000")
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Chmod(sock, 0))
	t.Setenv("REDIS_URL", "unix://"+sock)
	_, err = Connect("")
	if err == nil || !SandboxRefused(err) {
		t.Fatalf("a denied socket: %v, want SandboxRefused", err)
	}
	t.Setenv("REDIS_URL", "unix://"+filepath.Join(dir, "absent.sock"))
	if _, err := Connect(""); err == nil || SandboxRefused(err) {
		t.Fatalf("an absent socket: %v, want an error that is no sandbox", err)
	}
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"EPERM wrapped": {fmt.Errorf("dial: %w", &net.OpError{Op: "dial", Err: os.NewSyscallError("socket", syscall.EPERM)}), true},
		"ECONNREFUSED":  {&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, false},
		"another error": {errors.New("operation not permitted"), false},
		"nil":           {nil, false},
	} {
		if got := SandboxRefused(c.err); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
