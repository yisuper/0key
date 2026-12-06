package gateway

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const defaultRingCapacity = 500

// ActivityEntry records a single proxied LLM request.
type ActivityEntry struct {
	ID            int64     `json:"id"`
	Timestamp     time.Time `json:"timestamp"`
	AgentID       string    `json:"agent_id"`
	AgentName     string    `json:"agent_name"`
	Model         string    `json:"model"`
	UpstreamModel string    `json:"upstream_model,omitempty"`
	ProviderName  string    `json:"provider_name,omitempty"`
	KeyName       string    `json:"key_name,omitempty"`
	Protocol      string    `json:"protocol"`
	Path          string    `json:"path"`
	StatusCode    int       `json:"status_code"`
	LatencyMs     int64     `json:"latency_ms"`
	InputTokens      int64     `json:"input_tokens,omitempty"`
	OutputTokens     int64     `json:"output_tokens,omitempty"`
	CacheReadTokens  int64     `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64     `json:"cache_write_tokens,omitempty"`
	Error            string    `json:"error,omitempty"`
}

// ActivityFilter filters activity entries returned by List.
type ActivityFilter struct {
	AgentID    string
	ErrorsOnly bool
	Limit      int
}

// Stats summarizes gateway request metrics.
type Stats struct {
	TotalRequests int64   `json:"total_requests"`
	TodayRequests int64   `json:"today_requests"`
	TodayErrors   int64   `json:"today_errors"`
	ErrorRate     float64 `json:"error_rate"`
	P50LatencyMs  int64   `json:"p50_latency_ms"`
}

// ActivityLog keeps an in-memory ring buffer of recent requests, appends them
// to a JSONL file when configured, and notifies live subscribers.
type ActivityLog struct {
	mu          sync.RWMutex
	entries     []ActivityEntry
	capacity    int
	filePath    string
	nextID      atomic.Int64
	subscribers map[uint64]chan ActivityEntry
	nextSubID   uint64
}

// NewActivityLog creates an ActivityLog. If filePath is non-empty, existing
// entries are loaded (up to capacity) and new entries are appended as JSONL.
func NewActivityLog(filePath string, capacity int) *ActivityLog {
	if capacity <= 0 {
		capacity = defaultRingCapacity
	}
	a := &ActivityLog{
		entries:     make([]ActivityEntry, 0, capacity),
		capacity:    capacity,
		filePath:    filePath,
		subscribers: make(map[uint64]chan ActivityEntry),
	}
	if filePath != "" {
		a.loadFromFile()
	}
	return a
}

func (a *ActivityLog) loadFromFile() {
	f, err := os.Open(a.filePath)
	if err != nil {
		return
	}
	defer f.Close()

	var loaded []ActivityEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e ActivityEntry
		if err := json.Unmarshal(line, &e); err != nil {
			continue
		}
		loaded = append(loaded, e)
	}
	if len(loaded) > a.capacity {
		loaded = loaded[len(loaded)-a.capacity:]
	}
	var maxID int64
	for _, e := range loaded {
		if e.ID > maxID {
			maxID = e.ID
		}
	}
	a.entries = append(a.entries, loaded...)
	a.nextID.Store(maxID)
}

// Record stores an activity entry, persists it to disk, and broadcasts it.
func (a *ActivityLog) Record(e ActivityEntry) ActivityEntry {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now()
	}
	e.ID = a.nextID.Add(1)

	a.mu.Lock()
	if len(a.entries) >= a.capacity {
		copy(a.entries, a.entries[1:])
		a.entries[len(a.entries)-1] = e
	} else {
		a.entries = append(a.entries, e)
	}
	subs := make([]chan ActivityEntry, 0, len(a.subscribers))
	for _, ch := range a.subscribers {
		subs = append(subs, ch)
	}
	filePath := a.filePath
	a.mu.Unlock()

	if filePath != "" {
		_ = appendJSONL(filePath, e)
	}
	for _, ch := range subs {
		select {
		case ch <- e:
		default:
		}
	}
	return e
}

// List returns matching entries ordered newest-first.
func (a *ActivityLog) List(f ActivityFilter) []ActivityEntry {
	a.mu.RLock()
	defer a.mu.RUnlock()

	limit := f.Limit
	if limit <= 0 {
		limit = len(a.entries)
	}
	out := make([]ActivityEntry, 0, min(limit, len(a.entries)))
	for i := len(a.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := a.entries[i]
		if f.AgentID != "" && e.AgentID != f.AgentID && e.AgentName != f.AgentID {
			continue
		}
		if f.ErrorsOnly && !isErrorEntry(e) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Stats computes today's request count, error rate, and p50 latency.
func (a *ActivityLog) Stats() Stats {
	a.mu.RLock()
	defer a.mu.RUnlock()

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	var st Stats
	st.TotalRequests = int64(len(a.entries))
	latencies := make([]int64, 0, len(a.entries))
	for _, e := range a.entries {
		if !e.Timestamp.Before(todayStart) {
			st.TodayRequests++
			if isErrorEntry(e) {
				st.TodayErrors++
			}
			latencies = append(latencies, e.LatencyMs)
		}
	}
	if st.TodayRequests > 0 {
		st.ErrorRate = float64(st.TodayErrors) / float64(st.TodayRequests)
	}
	if len(latencies) > 0 {
		slices.Sort(latencies)
		st.P50LatencyMs = latencies[len(latencies)/2]
	}
	return st
}

// Subscribe returns a channel receiving new activity entries and an unsubscribe func.
func (a *ActivityLog) Subscribe() (<-chan ActivityEntry, func()) {
	ch := make(chan ActivityEntry, 32)
	a.mu.Lock()
	a.nextSubID++
	id := a.nextSubID
	a.subscribers[id] = ch
	a.mu.Unlock()

	return ch, func() {
		a.mu.Lock()
		if c, ok := a.subscribers[id]; ok {
			delete(a.subscribers, id)
			close(c)
		}
		a.mu.Unlock()
	}
}

func isErrorEntry(e ActivityEntry) bool {
	return e.StatusCode == 0 || e.StatusCode >= 400
}

func appendJSONL(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}
