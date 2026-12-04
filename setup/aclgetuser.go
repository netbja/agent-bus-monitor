package setup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/redis/go-redis/v9"
)

// ACL GETUSER read into Canon (acl-sync §3): Redis and Valkey rewrite the
// rules they are given, so the broker's own form is the one compared.

func (r RedisUsers) Rules(ctx context.Context, user string) (Canon, bool, error) {
	v, err := r.C.Do(ctx, "ACL", "GETUSER", user).Result()
	if errors.Is(err, redis.Nil) {
		return Canon{}, false, nil
	}
	if err != nil {
		return Canon{}, false, err
	}
	if v == nil {
		return Canon{}, false, nil
	}
	c, err := canonOf(v)
	return c, err == nil, err
}

func (r RedisUsers) Probe(ctx context.Context, rules []string) (Canon, error) {
	name, err := newProbeName()
	if err != nil {
		return Canon{}, err
	}
	set := probeArgs(name, rules)
	var get *redis.Cmd
	_, err = r.C.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Do(ctx, set...)
		get = p.Do(ctx, "ACL", "GETUSER", name)
		p.Do(ctx, "ACL", "DELUSER", name)
		return nil
	})
	if err != nil {
		return Canon{}, err
	}
	v, err := get.Result()
	if err != nil {
		return Canon{}, err
	}
	return canonOf(v)
}

// probeArgs is the probe's ACL SETUSER: reset, off, no password, then
// rules (acl-sync §3: never a login, even for the instant it lives).
func probeArgs(name string, rules []string) []any {
	set := []any{"ACL", "SETUSER", name, "reset", "off", "resetpass"}
	for _, x := range rules {
		set = append(set, x)
	}
	return set
}

// canonOf reads a GETUSER reply (RESP2's flat list or RESP3's map): flags
// and passwords apart, every other field into tokens, commands, keys and
// channels first, then the others by name ("name=token"), then each
// selector as one "(...)" token, in the broker's order.
func canonOf(v any) (Canon, error) {
	f, err := fieldsOf(v)
	if err != nil {
		return Canon{}, err
	}
	var c Canon
	flags, err := words(f["flags"])
	if err != nil {
		return Canon{}, fmt.Errorf("flags: %w", err)
	}
	c.On, c.NoPass = slices.Contains(flags, "on"), slices.Contains(flags, "nopass")
	for _, x := range flags {
		if x != "on" && x != "off" && x != "nopass" {
			c.Flags = append(c.Flags, x)
		}
	}
	slices.Sort(c.Flags)
	if c.Hashes, err = words(f["passwords"]); err != nil {
		return Canon{}, fmt.Errorf("passwords: %w", err)
	}
	c.Rules, err = ruleTokens(f)
	if err != nil {
		return Canon{}, err
	}
	sels, ok := f["selectors"].([]any)
	if f["selectors"] != nil && !ok {
		return Canon{}, fmt.Errorf("selectors: %T", f["selectors"])
	}
	for _, s := range sels {
		sf, err := fieldsOf(s)
		if err != nil {
			return Canon{}, fmt.Errorf("selector: %w", err)
		}
		t, err := ruleTokens(sf)
		if err != nil {
			return Canon{}, fmt.Errorf("selector: %w", err)
		}
		c.Rules = append(c.Rules, "("+strings.Join(t, " ")+")")
	}
	return c, nil
}

func ruleTokens(f map[string]any) ([]string, error) {
	var out, rest []string
	for k := range f {
		switch k {
		case "flags", "passwords", "selectors", "commands", "keys", "channels":
		default:
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	for _, k := range append([]string{"commands", "keys", "channels"}, rest...) {
		w, err := words(f[k])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		for _, x := range w {
			if k != "commands" && k != "keys" && k != "channels" {
				x = k + "=" + x
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// fieldsOf is a reply's name to value pairs.
func fieldsOf(v any) (map[string]any, error) {
	out := map[string]any{}
	switch m := v.(type) {
	case map[any]any:
		for k, x := range m {
			s, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("a field named %T", k)
			}
			out[s] = x
		}
	case map[string]any:
		for k, x := range m {
			out[k] = x
		}
	case []any:
		if len(m)%2 != 0 {
			return nil, errors.New("an odd reply")
		}
		for i := 0; i < len(m); i += 2 {
			s, ok := m[i].(string)
			if !ok {
				return nil, fmt.Errorf("a field named %T", m[i])
			}
			out[s] = m[i+1]
		}
	default:
		return nil, fmt.Errorf("a reply of %T", v)
	}
	return out, nil
}

// words is a field's tokens: a string split on spaces, or a list of
// strings; nil none.
func words(v any) ([]string, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		return strings.Fields(x), nil
	case []any:
		var out []string
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("an item of %T", e)
			}
			out = append(out, strings.Fields(s)...)
		}
		return out, nil
	}
	return nil, fmt.Errorf("a value of %T", v)
}
