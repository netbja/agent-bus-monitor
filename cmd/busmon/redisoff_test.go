package main

import (
	"context"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/brokerrt"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
)

// Turning Redis off is refused while a project that did not move is there, which would
// be in no list; without one it is written.
func TestSettingsRedisOffKeepsItsProjects(t *testing.T) {
	testredis.Configure(t)
	opt, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	opt.DB = 9 // alone there: other tests' projects are on the same Redis
	r := redis.NewClient(opt)
	defer r.Close()
	ctx := context.Background()
	if err := r.HSet(ctx, "stayed-behind:agents", "x", "{}").Err(); err != nil {
		t.Skip("no database 9: ", err)
	}
	defer r.FlushDB(ctx)
	url := opt.Addr + "?db=9"
	if opt.Network == "unix" {
		url = "unix://" + url
	} else {
		url = "redis://" + opt.Addr + "/9"
	}
	off := func() (Model, string) {
		getenv := settingsEnv(t, "", "", map[string]string{"AGENT_BUS_NO_UPDATE_CHECK": "1", "XDG_STATE_HOME": t.TempDir(), "REDIS_URL": url, "HOME": t.TempDir()})
		var themed string
		m := selectSetting(t, press(t, settingsShell(t, getenv, &themed), 'C'), "broker.redis")
		for _, k := range []tea.Key{{Code: tea.KeyEnter}, kSpace, {Code: tea.KeyEnter}} {
			m = press(t, m, k)
		}
		return m, fileValue(t, getenv, "broker.redis")
	}
	if m, got := off(); got != "" || !strings.Contains(m.rd.top().set.err, "stayed-behind") {
		t.Errorf("written %q over a project on Redis, or not said", got)
	}
	r.FlushDB(ctx)
	if _, got := off(); got != "off" {
		t.Errorf("with nothing there: %q", got)
	}
}

// The Redis card and its page say that there is none, and ask docker nothing.
func TestRedisCardWithoutRedis(t *testing.T) {
	run := func(context.Context, string, ...string) (string, error) { t.Error("docker is asked"); return "", nil }
	f := gatherServices(context.Background(), infoOff{}, "demo", nil, nil, "host", run, nil, brokerrt.Docker)
	var card []string
	for _, l := range redisCard(f.redis) {
		card = append(card, lineText(l))
	}
	if s := strings.Join(card, "\n"); !strings.Contains(s, "broker.redis is off") || strings.Contains(s, "?") {
		t.Errorf("the card: %s", s)
	}
	p := gatherRedisPage(context.Background(), infoOff{}, run, func(string) string { return "" }, "")
	if !strings.Contains(p.err, "broker.redis is off") {
		t.Errorf("the page: %+v", p)
	}
}

// infoOff is a reader whose host has no Redis.
type infoOff struct{ busReader }

func (infoOff) RedisInfo(context.Context) (bus.RedisInfo, error) {
	return bus.RedisInfo{}, bus.ErrRedisOff
}
func (infoOff) RedisDetail(context.Context) (bus.RedisDetail, error) {
	return bus.RedisDetail{}, bus.ErrRedisOff
}
