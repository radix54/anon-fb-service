package logx

import (
	"bytes"
	"encoding/json/v2"
	"log/slog"
	"strings"
	"testing"
)

// lines logs through a logger built with allowed and returns each JSON line
// decoded as a map.
func lines(t *testing.T, allowed []string, log func(*slog.Logger)) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	log(New(&buf, allowed...))
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestKeepsOnlyAllowedKeys(t *testing.T) {
	got := lines(t, []string{"rid", "err"}, func(l *slog.Logger) {
		l.Info("round opened", "rid", "r-1", "ip", "192.0.2.1", "user_agent", "x", "sub", "s-1")
	})
	want := map[string]any{"level": "INFO", "msg": "round opened", "rid": "r-1"}
	if len(got) != 1 || len(got[0]) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s = %v, want %v", k, got[0][k], v)
		}
	}
}

func TestDropsTime(t *testing.T) {
	got := lines(t, []string{"time"}, func(l *slog.Logger) { l.Warn("x") })
	if _, ok := got[0]["time"]; ok {
		t.Fatalf("time logged: %v", got[0])
	}
}

func TestDropsGroups(t *testing.T) {
	got := lines(t, []string{"rid", "req"}, func(l *slog.Logger) {
		l.Info("x", slog.Group("req", "rid", "r-1", "ip", "192.0.2.1"))
		l.WithGroup("req").Info("y", "rid", "r-2")
	})
	for _, m := range got {
		if len(m) != 2 {
			t.Errorf("group attributes logged: %v", m)
		}
	}
}

func TestWithKeepsAllowList(t *testing.T) {
	got := lines(t, []string{"rid"}, func(l *slog.Logger) {
		l.With("rid", "r-1", "ip", "192.0.2.1").Error("failed")
	})
	if got[0]["rid"] != "r-1" || got[0]["ip"] != nil || got[0]["level"] != "ERROR" {
		t.Fatalf("got %v", got[0])
	}
}

func TestNoKeysAllowed(t *testing.T) {
	got := lines(t, nil, func(l *slog.Logger) { l.Info("listening", "addr", ":8080") })
	if len(got[0]) != 2 || got[0]["msg"] != "listening" {
		t.Fatalf("got %v", got[0])
	}
}
