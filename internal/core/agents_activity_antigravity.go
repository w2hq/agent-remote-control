package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type antigravityActivityMonitor struct {
	sync.Mutex
	sampled time.Time
	active  []object
}

type antigravityRun struct {
	root, session, parent, title, status string
	updated, input                       time.Time
	step                                 int64
	waiting, killed                      bool
}

// A crashed runtime can leave a RUNNING summary behind. A growing transcript
// can keep an explicit run fresh, but no individual step can start a run.
const antigravityRunSilence = 30 * time.Minute

func (m *antigravityActivityMonitor) sample(ctx context.Context, at time.Time) []object {
	m.Lock()
	defer m.Unlock()
	if !at.Before(m.sampled) && at.Sub(m.sampled) < 2*time.Second {
		return m.active
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	latest := map[string]antigravityRun{}
	for _, root := range antigravityConversationRoots() {
		for _, run := range antigravityRuns(ctx, root, at) {
			old, found := latest[run.session]
			if !found || run.updated.After(old.updated) || run.updated.Equal(old.updated) && !run.live() {
				latest[run.session] = run
			}
		}
	}
	var active []object
	for _, run := range latest {
		if ctx.Err() != nil {
			return nil
		}
		if !run.live() {
			continue
		}
		if row := run.activity(ctx, at); row != nil {
			active = append(active, row)
		}
	}
	if ctx.Err() == nil {
		m.active, m.sampled = active, at
	}
	return active
}

func (run antigravityRun) live() bool {
	if run.killed {
		return false
	}
	switch run.status {
	case "RUNNING", "BUSY", "CANCELING", "ACTIVE", "WAITING":
		return true
	case "IDLE":
		return run.waiting
	}
	return false
}

func antigravityTime(value string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, strings.Replace(value, " ", "T", 1))
	return at
}

func antigravityRuns(ctx context.Context, root string, at time.Time) []antigravityRun {
	path := filepath.Join(root, "conversation_summaries.db")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	// Read a short SQLite snapshot including committed WAL frames. Do not copy
	// the history database or decode the raw conversation blobs on every poll.
	db, err := openAntigravitySummaries(path, "")
	if err != nil {
		return nil
	}
	defer db.Close()
	// Older Desktop indexes track the run status but have no waiting-step flag.
	// Check each root separately: Desktop and CLI can have different schemas.
	var hasWaiting bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM pragma_table_info('conversation_summaries') WHERE name = 'has_waiting_steps'
	)`).Scan(&hasWaiting)
	if err != nil {
		return nil
	}
	waiting := "0"
	if hasWaiting {
		waiting = "coalesce(has_waiting_steps, 0)"
	}
	// Keep recent terminal rows too: Desktop and CLI may index the same ID.
	rows, err := db.QueryContext(ctx, `SELECT conversation_id, status, coalesce(last_modified_time, ''),
		coalesce(parent_conversation_id, ''), substr(coalesce(title, ''), 1, 120),
		coalesce(last_user_input_time, ''), coalesce(last_user_input_step_index, -1),
		`+waiting+`, coalesce(killed, 0) FROM conversation_summaries
		WHERE status NOT IN ('CASCADE_RUN_STATUS_IDLE', '') OR `+waiting+` = 1
		OR julianday(last_modified_time) >= julianday(?)`, at.Add(-antigravityRunSilence).UTC().Format(time.RFC3339))
	if err != nil {
		return nil
	}
	defer rows.Close()
	var runs []antigravityRun
	for rows.Next() {
		run := antigravityRun{root: root}
		var updated, input string
		err := rows.Scan(&run.session, &run.status, &updated, &run.parent, &run.title, &input, &run.step, &run.waiting, &run.killed)
		if err != nil || uuid.Validate(run.session) != nil {
			continue
		}
		run.updated, run.input = antigravityTime(updated), antigravityTime(input)
		run.status = strings.TrimPrefix(strings.ToUpper(run.status), "CASCADE_RUN_STATUS_")
		runs = append(runs, run)
	}
	if rows.Err() != nil {
		return nil
	}
	return runs
}

func (run antigravityRun) activity(ctx context.Context, at time.Time) object {
	path := filepath.Join(run.root, "brain", run.session, filepath.FromSlash(antigravityTranscript))
	info, err := os.Stat(path)
	hasLog := err == nil && info.Mode().IsRegular()
	last := run.updated
	if hasLog && info.ModTime().After(last) {
		last = info.ModTime()
	}
	if last.After(at.Add(5*time.Second)) || at.Sub(last) > antigravityRunSilence {
		return nil
	}
	row := object{"id": run.session, "nativeSessionId": run.session, "source": "transcript",
		"title": redactTaskOutput(run.title), "headline": "", "timeline": hasLog,
		"phase": "thinking", "phaseSince": nil}
	if uuid.Validate(run.parent) == nil && run.parent != run.session {
		row["parentSessionId"], row["relationKind"] = run.parent, "subagent"
	}
	if !run.input.IsZero() && !run.input.After(at) {
		row["turnStartedAt"] = run.input.UTC().Format(time.RFC3339Nano)
		if run.step >= 0 {
			row["turnId"] = wire(run.step)
		}
	}
	if hasLog {
		run.readTail(ctx, path, info.Size(), row, at)
	}
	if run.waiting || run.status == "WAITING" {
		// The native flag does not say whether a question or approval is pending.
		row["phase"], row["phaseSince"] = "interaction", nil
	}
	return row
}

func (run antigravityRun) readTail(ctx context.Context, path string, size int64, row object, at time.Time) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	start := max(0, size-agentNativeTail)
	steps, err := nativeTranscriptRead(ctx, file, start, size-start, start != 0, true)
	if err != nil {
		return
	}
	for _, step := range steps {
		when := nativeConversationTime(step, "created_at")
		if when.IsZero() || when.After(at) || when.Before(run.input) {
			continue
		}
		if step["type"] == "USER_INPUT" {
			row["turnStartedAt"] = step["created_at"]
			delete(row, "dispatchSummary")
			delete(row, "turnId")
			if index, ok := uintValue(step["step_index"]); ok {
				row["turnId"] = wire(index)
			}
		}
		if step["type"] == "PLANNER_RESPONSE" {
			if dispatch := antigravityNativeDispatch(step); dispatch != nil {
				row["dispatchSummary"] = dispatch
			}
		}
		phase := "thinking"
		if len(arr(step["tool_calls"])) != 0 || step["type"] == "GENERIC" && step["status"] == "RUNNING" {
			phase = "tool"
		}
		if row["phase"] != phase || row["phaseSince"] == nil || step["type"] == "USER_INPUT" {
			row["phase"], row["phaseSince"] = phase, step["created_at"]
		}
	}
}
