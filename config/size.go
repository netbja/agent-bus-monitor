package config

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// ParseSize reads a memory size in systemd's syntax (agent-resource-limits
// §8): a number of bytes above 0, or one with a K, M, G or T suffix, base 1024
// ("8G", "1.5G", "512M"). Nothing else: no "B", no space, no percentage.
func ParseSize(s string) (int64, error) {
	bad := errors.New(`want a size such as "8G" or "512M"`)
	num, mult := s, 1.0
	if n := len(s); n > 0 {
		if i := strings.IndexByte("KMGT", s[n-1]); i >= 0 {
			num, mult = s[:n-1], math.Pow(1024, float64(i+1))
		}
	}
	if num == "" || strings.Trim(num, "0123456789.") != "" || num[0] == '.' || num[len(num)-1] == '.' {
		return 0, bad
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f <= 0 || f*mult >= math.MaxInt64 || int64(f*mult) < 1 {
		return 0, bad
	}
	return int64(f * mult), nil
}

// fileSize is a size (ParseSize).
func fileSize(v any) (any, string) {
	const want = `want a size such as "2G" or "512M"`
	s, ok := v.(string)
	if !ok {
		return nil, want
	}
	if _, err := ParseSize(s); err != nil {
		return nil, want
	}
	return s, ""
}

// fileSizeOrOff is a size (ParseSize) or "off".
func fileSizeOrOff(v any) (any, string) {
	const want = `want a size such as "8G", or "off"`
	s, ok := v.(string)
	if !ok {
		return nil, want
	}
	if s == "off" {
		return s, ""
	}
	if _, err := ParseSize(s); err != nil {
		return nil, want
	}
	return s, ""
}

// Auto is the value of a limit agentbus computes from the machine.
const Auto = "auto"

// fileOrAuto is Auto or what file takes.
func fileOrAuto(file func(any) (any, string), want string) func(any) (any, string) {
	return func(v any) (any, string) {
		if v == Auto {
			return v, ""
		}
		if got, why := file(v); why == "" {
			return got, ""
		}
		return nil, want
	}
}

// fileSlots is a number of slots, as a number or as text, Auto or "off".
func fileSlots(v any) (any, string) {
	const want = `want "auto", a whole number above 0, or "off"`
	switch x := v.(type) {
	case int64:
		if x > 0 && x <= math.MaxInt32 {
			return strconv.FormatInt(x, 10), ""
		}
	case string:
		if x == Auto || x == "off" {
			return x, ""
		}
		if n, err := strconv.ParseInt(x, 10, 32); err == nil && n > 0 && strconv.FormatInt(n, 10) == x {
			return x, ""
		}
	}
	return nil, want
}

// LimitBytes is a memory limit (fileMemoryLimit's syntax: a size, a
// percentage of RAM, or off) as memory.max takes it: a number of bytes, ""
// for off; ram is the host's total memory, needed for a percentage. A
// delegated holder writes it itself (resource-limits §12.6), where systemd
// took the limit as written.
func LimitBytes(limit string, ram int64) (string, error) {
	if limit == "off" {
		return "", nil
	}
	if _, why := fileMemoryLimit(limit); why != "" {
		return "", errors.New(why)
	}
	if pct, ok := strings.CutSuffix(limit, "%"); ok {
		n, _ := strconv.Atoi(pct)
		if ram <= 0 {
			return "", errors.New("a percentage of RAM, and the RAM is unknown")
		}
		return strconv.FormatInt(ram/100*int64(n)+ram%100*int64(n)/100, 10), nil
	}
	b, err := ParseSize(limit)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(b, 10), nil
}
