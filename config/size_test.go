package config

import "testing"

func TestParseSize(t *testing.T) {
	for s, want := range map[string]int64{"1": 1, "1048576": 1 << 20, "512M": 512 << 20, "8G": 8 << 30, "1.5G": 3 << 29, "2T": 2 << 40, "4K": 4096} {
		if got, err := ParseSize(s); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d %v, want %d", s, got, err, want)
		}
	}
	for _, s := range []string{"", "0", "0G", "-1G", "G", "4GB", "4g", "4 G", "1.G", ".5G", "1..5G", "70%", "off", "x", "4G\n", "99999999T"} {
		if got, err := ParseSize(s); err == nil {
			t.Errorf("ParseSize(%q) = %d, want an error", s, got)
		}
	}
}

// A memory limit as memory.max takes it (resource-limits §12.6): bytes, a
// percentage of RAM worked out, "" for off.
func TestLimitBytes(t *testing.T) {
	const ram = 16 << 30
	for in, want := range map[string]string{"off": "", "2G": "2147483648", "512M": "536870912", "30%": "5153960755", "100%": "17179869184"} {
		got, err := LimitBytes(in, ram)
		if err != nil || got != want {
			t.Errorf("LimitBytes(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0%", "101%", "x", "2GB"} {
		if _, err := LimitBytes(bad, ram); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	if _, err := LimitBytes("30%", 0); err == nil {
		t.Error("a percentage of unknown RAM taken")
	}
}

// limits.holder_self_max (§12.3): holder/self's cap, the person's, per host.
func TestHolderSelfMaxKey(t *testing.T) {
	k, ok := Lookup("limits.holder_self_max")
	if !ok || k.Default != "2G" || !k.PersonOnly || !k.MachineOnly || k.Env != "" {
		t.Fatalf("%+v %v", k, ok)
	}
	if _, why := k.file("1G"); why != "" {
		t.Fatalf("1G: %s", why)
	}
	if _, why := k.file("lots"); why == "" {
		t.Fatal("lots taken")
	}
}
