// Package logbuf buffers redacted slog records in a bounded in-memory ring for the WebUI.
package logbuf

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Mankvis/octobackup/internal/config"
)

const DefaultCapacity = 500

type Entry struct {
	Seq   uint64         `json:"seq"`
	Time  time.Time      `json:"time"`
	Level string         `json:"level"`
	Msg   string         `json:"msg"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

type Buffer struct {
	mu     sync.RWMutex
	ring   []Entry
	head   int
	count  int
	seq    uint64
	redact *strings.Replacer
}

// NewRedactor builds a credential redactor matching backup.New secret variants.
func NewRedactor(cfg config.Config) *strings.Replacer {
	var pairs []string
	add := func(value string) {
		if value != "" {
			pairs = append(pairs, value, "[REDACTED]", url.QueryEscape(value), "[REDACTED]", url.PathEscape(value), "[REDACTED]")
		}
	}
	for _, s := range cfg.Sources {
		if s.Token != "" {
			add(base64.StdEncoding.EncodeToString([]byte("x-access-token:" + s.Token)))
			add(s.Token)
		}
	}
	for _, a := range cfg.Accounts {
		if a.Token != "" {
			add(base64.StdEncoding.EncodeToString([]byte("x-access-token:" + a.Token)))
			add(a.Token)
		}
	}
	for _, t := range cfg.Targets {
		if t.Token != "" {
			add(base64.StdEncoding.EncodeToString([]byte("x-access-token:" + t.Token)))
			add(base64.StdEncoding.EncodeToString([]byte("oauth2:" + t.Token)))
			add(base64.RawURLEncoding.EncodeToString([]byte(t.Token)))
			add(t.Token)
		}
		add(t.ClientSecret)
		if t.Type == "webdav" && t.Username != "" && t.Token != "" {
			add(base64.StdEncoding.EncodeToString([]byte(t.Username + ":" + t.Token)))
		}
		var oauth map[string]any
		if json.Unmarshal([]byte(t.Token), &oauth) == nil {
			for _, key := range []string{"access_token", "refresh_token"} {
				if v, ok := oauth[key].(string); ok {
					add(v)
				}
			}
		}
	}
	add(cfg.HTTP.Token)
	return strings.NewReplacer(pairs...)
}

func NewBuffer(capacity int, redact *strings.Replacer) *Buffer {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	if redact == nil {
		redact = strings.NewReplacer()
	}
	return &Buffer{ring: make([]Entry, capacity), redact: redact}
}

// SetRedactor swaps the credential redactor atomically (used after config hot-reload).
func (b *Buffer) SetRedactor(redact *strings.Replacer) {
	if b == nil {
		return
	}
	if redact == nil {
		redact = strings.NewReplacer()
	}
	b.mu.Lock()
	b.redact = redact
	b.mu.Unlock()
}

func (b *Buffer) redactText(s string) string {
	b.mu.RLock()
	r := b.redact
	b.mu.RUnlock()
	if r == nil {
		return s
	}
	return r.Replace(s)
}

func (b *Buffer) append(entry Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	entry.Seq = b.seq
	b.ring[b.head] = entry
	b.head = (b.head + 1) % len(b.ring)
	if b.count < len(b.ring) {
		b.count++
	}
}

// Query returns entries with seq > since matching minLevel (DEBUG/INFO/WARN/ERROR or empty/ALL).
// When since == 0, it returns up to the latest limit matching entries in chronological order.
// When since > 0, it returns chronological entries after since up to limit.
func (b *Buffer) Query(since uint64, minLevel string, limit int) (entries []Entry, nextSeq uint64, truncated bool) {
	if limit <= 0 {
		limit = 200
	}
	if limit > DefaultCapacity {
		limit = DefaultCapacity
	}
	threshold := parseMinLevel(minLevel)

	b.mu.RLock()
	defer b.mu.RUnlock()

	if b.count == 0 {
		return []Entry{}, b.seq, false
	}
	start := (b.head - b.count + len(b.ring)) % len(b.ring)
	oldestSeq := b.ring[start].Seq
	if since > 0 && since+1 < oldestSeq {
		truncated = true
	}

	matched := make([]Entry, 0, min(b.count, limit))
	for i := 0; i < b.count; i++ {
		e := b.ring[(start+i)%len(b.ring)]
		if e.Seq <= since {
			continue
		}
		if levelRank(e.Level) < threshold {
			continue
		}
		matched = append(matched, cloneEntry(e))
	}

	if len(matched) == 0 {
		return []Entry{}, b.seq, truncated
	}
	if since == 0 && len(matched) > limit {
		matched = matched[len(matched)-limit:]
		truncated = true
	} else if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, matched[len(matched)-1].Seq, truncated
}

func cloneEntry(e Entry) Entry {
	if len(e.Attrs) == 0 {
		return e
	}
	cp := make(map[string]any, len(e.Attrs))
	for k, v := range e.Attrs {
		cp[k] = v
	}
	e.Attrs = cp
	return e
}

func parseMinLevel(level string) int {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "DEBUG":
		return 1
	case "INFO":
		return 2
	case "WARN", "WARNING":
		return 3
	case "ERROR":
		return 4
	default:
		return 0
	}
}

func levelRank(level string) int {
	switch strings.ToUpper(level) {
	case "DEBUG":
		return 1
	case "INFO":
		return 2
	case "WARN", "WARNING":
		return 3
	case "ERROR":
		return 4
	default:
		return 2
	}
}

// RingHandler wraps an inner slog.Handler and tees redacted records into a shared *Buffer.
type RingHandler struct {
	inner  slog.Handler
	buf    *Buffer
	attrs  []slog.Attr
	groups []string
}

func NewRingHandler(inner slog.Handler, buf *Buffer) *RingHandler {
	return &RingHandler{inner: inner, buf: buf}
}

func (h *RingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.inner != nil {
		return h.inner.Enabled(ctx, level)
	}
	return true
}

func (h *RingHandler) Handle(ctx context.Context, record slog.Record) error {
	if h.buf != nil {
		attrs := make(map[string]any)
		prefix := strings.Join(h.groups, ".")
		for _, a := range h.attrs {
			h.collectAttr(attrs, prefix, a)
		}
		record.Attrs(func(a slog.Attr) bool {
			h.collectAttr(attrs, prefix, a)
			return true
		})
		ts := record.Time
		if ts.IsZero() {
			ts = time.Now()
		}
		entry := Entry{
			Time:  ts.UTC(),
			Level: record.Level.String(),
			Msg:   h.buf.redactText(record.Message),
		}
		if len(attrs) > 0 {
			entry.Attrs = attrs
		}
		h.buf.append(entry)
	}
	if h.inner != nil {
		return h.inner.Handle(ctx, record)
	}
	return nil
}

func (h *RingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	combined := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	combined = append(combined, h.attrs...)
	combined = append(combined, attrs...)
	var inner slog.Handler
	if h.inner != nil {
		inner = h.inner.WithAttrs(attrs)
	}
	return &RingHandler{inner: inner, buf: h.buf, attrs: combined, groups: append([]string(nil), h.groups...)}
}

func (h *RingHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	groups := append(append([]string(nil), h.groups...), name)
	var inner slog.Handler
	if h.inner != nil {
		inner = h.inner.WithGroup(name)
	}
	return &RingHandler{inner: inner, buf: h.buf, attrs: append([]slog.Attr(nil), h.attrs...), groups: groups}
}

func (h *RingHandler) collectAttr(dst map[string]any, prefix string, attr slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	key := attr.Key
	if prefix != "" && key != "" {
		key = prefix + "." + key
	}
	if attr.Value.Kind() == slog.KindGroup {
		for _, child := range attr.Value.Group() {
			h.collectAttr(dst, key, child)
		}
		return
	}
	if key == "" {
		return
	}
	dst[h.buf.redactText(key)] = h.sanitizeValue(attr.Value)
}

func (h *RingHandler) sanitizeValue(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return h.buf.redactText(v.String())
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().UTC().Format(time.RFC3339Nano)
	default:
		return h.buf.redactText(fmt.Sprint(v.Any()))
	}
}
