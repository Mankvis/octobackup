package logbuf

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"strings"
	"testing"

	"github.com/Mankvis/octobackup/internal/config"
)

func TestRingHandlerRedactionGroupsAndPagination(t *testing.T) {
	const secret = "ghp_super_secret_token"
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + secret))
	cfg := config.Config{
		Sources: []config.Source{{ID: "gh", Token: secret}},
		HTTP:    config.HTTP{Token: "api-secret"},
	}
	buf := NewBuffer(3, NewRedactor(cfg))
	var out bytes.Buffer
	inner := slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})
	logger := slog.New(NewRingHandler(inner, buf))

	logger.Debug("debug message", "k", "v")
	logger.With("component", "backup").WithGroup("git").Info("msg "+secret, "auth", encoded, "repo", "alice/demo")
	logger.Warn("warn message", "api", "api-secret")
	logger.Error("error message")

	// Capacity 3: seq 1 was evicted, leaving seq 2, 3, 4.
	entries, nextSeq, truncated := buf.Query(0, "", 200)
	if len(entries) != 3 || nextSeq != 4 || truncated {
		t.Fatalf("query all: len=%d nextSeq=%d truncated=%v", len(entries), nextSeq, truncated)
	}
	if entries[0].Seq != 2 || strings.Contains(entries[0].Msg, secret) {
		t.Fatalf("entry 0 not redacted: %+v", entries[0])
	}
	if entries[0].Attrs["git.repo"] != "alice/demo" {
		t.Fatalf("expected repo name preserved in grouped attr: %+v", entries[0].Attrs)
	}
	if authVal, _ := entries[0].Attrs["git.auth"].(string); strings.Contains(authVal, encoded) || authVal != "[REDACTED]" {
		t.Fatalf("base64 auth not redacted: %+v", entries[0].Attrs)
	}
	if apiVal, _ := entries[1].Attrs["api"].(string); apiVal != "[REDACTED]" {
		t.Fatalf("api token not redacted: %+v", entries[1].Attrs)
	}

	// Incremental query with evicted since triggers truncated=true.
	entries, nextSeq, truncated = buf.Query(0, "WARN", 10)
	if len(entries) != 2 || nextSeq != 4 || entries[0].Level != "WARN" || entries[1].Level != "ERROR" {
		t.Fatalf("level filter: %+v next=%d", entries, nextSeq)
	}
	entries, nextSeq, truncated = buf.Query(0, "", 2)
	if len(entries) != 2 || entries[0].Seq != 3 || entries[1].Seq != 4 || !truncated || nextSeq != 4 {
		t.Fatalf("limit initial: %+v next=%d trunc=%v", entries, nextSeq, truncated)
	}
	// Evicted seq check: since=0 isn't truncated by eviction; simulate since=1 when oldest is 3.
	logger.Info("fifth")
	entries, nextSeq, truncated = buf.Query(1, "", 10)
	if !truncated || len(entries) != 3 || entries[0].Seq != 3 || nextSeq != 5 {
		t.Fatalf("evicted since: %+v next=%d trunc=%v", entries, nextSeq, truncated)
	}
	// Polling with latest seq returns empty and preserves seq.
	entries, nextSeq, truncated = buf.Query(5, "", 10)
	if len(entries) != 0 || nextSeq != 5 || truncated {
		t.Fatalf("up-to-date poll: %+v next=%d trunc=%v", entries, nextSeq, truncated)
	}
}
