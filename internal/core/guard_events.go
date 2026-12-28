package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/whzxc/agent-remote-control/internal/canonjson"
)

type guardEvent struct {
	ID             string               `json:"id"`
	Opened         int64                `json:"opened"`
	Closed         *int64               `json:"closed,omitempty"`
	Released       *int64               `json:"released,omitempty"`
	Account        string               `json:"account"`
	Label          string               `json:"label,omitempty"`
	Verdict        string               `json:"verdict"`
	Probe          string               `json:"probe,omitempty"`
	Quarantine     string               `json:"quarantine,omitempty"`
	Review         string               `json:"review,omitempty"`
	ReviewDecision string               `json:"reviewDecision,omitempty"`
	Handoff        string               `json:"handoff,omitempty"`
	Prior          int64                `json:"prior,omitzero"`
	Parent         string               `json:"parent,omitempty"`
	Corrected      bool                 `json:"corrected,omitzero"`
	Sessions       []*guardEventSession `json:"sessions"`
	Alerts         []object             `json:"alerts"`
	Journal        []object             `json:"journal"`
}

type guardEventSession struct {
	ID     string   `json:"id"`
	Title  string   `json:"title,omitempty"`
	Thread string   `json:"thread,omitempty"`
	Tools  []string `json:"tools,omitempty"`
	Kind   string   `json:"kind,omitempty"`
}

func (e *guardEvent) session(id, kind string) *guardEventSession {
	if e == nil || !guardSession.MatchString(id) {
		return nil
	}
	for _, s := range e.Sessions {
		if s.ID == id {
			if s.Kind == "" {
				s.Kind = guardCode(kind)
			}
			return s
		}
	}
	s := &guardEventSession{ID: id, Kind: guardCode(kind)}
	e.Sessions = append(e.Sessions, s)
	return s
}

// Guard is an optional per-user integration. An isolated ARC must never fall
// through to the user's live ledger, account labels or native session index.
func guardLedger() (*sql.DB, string) {
	if filepath.Clean(root()) != defaultStateRoot() {
		return nil, ""
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil, ""
	}
	dir := filepath.Join(home, ".magpie-model-guard")
	var config struct{ Arc, Data string }
	if !guardMetadata(filepath.Join(dir, "config.json"), &config) || !filepath.IsAbs(config.Arc) {
		return nil, ""
	}
	db := guardReadDB(filepath.Join(dir, "guard.sqlite"))
	return db, config.Data
}

func guardMetadata(path string, dest any) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && canonjson.Unmarshal(data, dest) == nil
}

func guardReadDB(path string) *sql.DB {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil
	}
	options := url.Values{"mode": {"ro"}, "_pragma": {"busy_timeout(100)", "query_only(1)", "trusted_schema(0)"}}
	// A dormant WAL database has no sidecars. A normal read-only open can
	// create them, whereas immutable would miss commits in a live WAL.
	if wal, err := os.Lstat(path + "-wal"); os.IsNotExist(err) || err == nil && wal.Size() == 0 {
		options.Set("immutable", "1")
	} else if err != nil || !wal.Mode().IsRegular() {
		return nil
	} else if shm, err := os.Lstat(path + "-shm"); err != nil || !shm.Mode().IsRegular() {
		return nil
	}
	db, _ := openGuardSQLite(path, options)
	return db
}

func guardEvents(ctx context.Context) (object, error) {
	db, data := guardLedger()
	if db == nil {
		return object{"available": false, "online": false, "events": []object{}}, nil
	}
	defer db.Close()
	events, online, err := guardHistory(ctx, db)
	if err != nil {
		return nil, errors.New("cannot read local guard history")
	}
	if len(events) > 0 {
		guardAttachARC(ctx, events)
		guardAttachLabels(data, events)
		guardAttachTitles(ctx, events)
	}
	return object{"available": true, "online": online, "events": events}, nil
}

func guardHistory(ctx context.Context, db *sql.DB) ([]*guardEvent, bool, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	var heartbeat int64
	_ = tx.QueryRowContext(ctx, "SELECT value FROM health WHERE name='heartbeat'").Scan(&heartbeat)
	age := time.Now().UnixMilli() - heartbeat
	events := []*guardEvent{}
	index := map[string]*guardEvent{}
	rows, err := tx.QueryContext(ctx, `SELECT id,opened,closed,released,coalesce(account,''),verdict,coalesce(probe,''),coalesce(quarantine,''),
 coalesce(review,''),coalesce(reviewDecision,''),coalesce(handoff,'') FROM incidents ORDER BY opened DESC,id`)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		e := &guardEvent{Sessions: []*guardEventSession{}, Alerts: []object{}, Journal: []object{}}
		if err := rows.Scan(&e.ID, &e.Opened, &e.Closed, &e.Released, &e.Account, &e.Verdict, &e.Probe, &e.Quarantine, &e.Review, &e.ReviewDecision, &e.Handoff); err != nil {
			return nil, false, err
		}
		if guardCode(e.ID) == "" {
			continue
		}
		if !guardDigest.MatchString(e.Account) {
			e.Account = ""
		}
		for _, v := range []*string{&e.Verdict, &e.Probe, &e.Quarantine, &e.Review, &e.ReviewDecision, &e.Handoff} {
			*v = guardCode(*v)
		}
		events = append(events, e)
		index[e.ID] = e
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if err := guardAlerts(ctx, tx, index); err != nil {
		return nil, false, err
	}
	if err := guardJournal(ctx, tx, index); err != nil {
		return nil, false, err
	}
	return events, age >= 0 && age < 45000, nil
}

func guardAlerts(ctx context.Context, tx *sql.Tx, index map[string]*guardEvent) error {
	rows, err := tx.QueryContext(ctx, `SELECT a.incident,a.at,a.created,a.completed,a.blocked,a.phase,coalesce(a.recovered,''),
 coalesce(nullif(a.session,''),r.session,''),coalesce(r.kind,'') FROM alerts a LEFT JOIN routes r ON r.id=a.id
 WHERE a.incident IS NOT NULL ORDER BY a.at,a.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var incident, phase, recovered, session, kind string
		var at int64
		var created, completed *float64
		var blocked bool
		if err := rows.Scan(&incident, &at, &created, &completed, &blocked, &phase, &recovered, &session, &kind); err != nil {
			return err
		}
		if e := index[incident]; e != nil {
			e.session(session, kind)
			alert := object{"at": at, "phase": guardCode(phase), "blocked": blocked, "created": created, "completed": completed}
			if id := guardCode(recovered); id != "" {
				alert["recovered"] = id
			}
			e.Alerts = append(e.Alerts, alert)
		}
	}
	return rows.Err()
}

func guardAttachARC(ctx context.Context, events []*guardEvent) {
	db := guardReadDB(filepath.Join(root(), "guard", "events.sqlite"))
	if db == nil {
		return
	}
	defer db.Close()
	index := map[string]*guardEvent{}
	for _, e := range events {
		index[e.ID] = e
	}
	rows, err := db.QueryContext(ctx, `SELECT e.incident,e.session,
 coalesce((SELECT thread FROM observed WHERE response=e.response AND response<>'' AND session=e.session LIMIT 1),''),
 json_extract(e.signal,'$.previous'), json_extract(o.detail,'$.tool'), o.at, json_extract(o.detail,'$.evidenceRead')
 FROM exposure e JOIN incidents i ON i.id=e.incident
 LEFT JOIN observed o ON e.held=1 AND o.session=e.session AND o.at>=e.at AND (i.resolved IS NULL OR o.at<=i.resolved)
 AND o.event IN ('PreToolUse','PostToolUse')
 WHERE e.session<>'' ORDER BY e.at,o.seq`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var incident, session, thread string
		var previous, tool, at, read sql.NullString
		if rows.Scan(&incident, &session, &thread, &previous, &tool, &at, &read) != nil {
			return
		}
		e := index[incident]
		s := e.session(session, "")
		if s == nil {
			continue
		}
		if read.Valid && read.String == incident {
			e.Journal = append(e.Journal, object{"at": guardTimestamp(at.String), "event": "evidence-read", "data": object{}})
		}
		if guardSession.MatchString(thread) {
			s.Thread = thread
		}
		if e.Prior == 0 {
			if stamp, err := time.Parse(time.RFC3339Nano, previous.String); err == nil {
				e.Prior = stamp.UnixMilli()
			}
		}
		if name := guardCode(tool.String); name != "" && !slices.Contains(s.Tools, name) {
			s.Tools = append(s.Tools, name)
		}
	}
	for _, e := range events {
		slices.SortStableFunc(e.Journal, func(a, b object) int { return cmp.Compare(guardTimestamp(a["at"]), guardTimestamp(b["at"])) })
	}
}

var guardDigest = regexp.MustCompile("^[0-9a-f]{24}$")

func guardAttachLabels(dir string, events []*guardEvent) {
	if !filepath.IsAbs(dir) {
		return
	}
	home, err := os.UserHomeDir()
	rel, relErr := filepath.Rel(home, dir)
	if err != nil || relErr != nil || !filepath.IsLocal(rel) {
		return
	}
	var quotas map[string]json.RawMessage
	if !guardMetadata(filepath.Join(dir, "quotas.json"), &quotas) {
		return
	}
	labels := map[string]string{}
	for key := range quotas {
		email, ok := strings.CutPrefix(key, "codex/")
		name, _, valid := strings.Cut(email, "@")
		if !ok || !valid || name == "" {
			continue
		}
		prefix := []rune(name)
		labels[hash([]byte(strings.ToLower(email)))[:24]] = string(prefix[:min(4, len(prefix))]) + "…"
	}
	for _, e := range events {
		e.Label = labels[e.Account]
	}
}

func guardAttachTitles(ctx context.Context, events []*guardEvent) {
	home, err := nativeCodexHome()
	if err != nil || !filepath.IsAbs(home) {
		return
	}
	db := guardReadDB(codexArchiveDatabase(home))
	if db == nil {
		return
	}
	defer db.Close()
	// Native title may be the entire first user prompt. Only name is a display label.
	query, err := db.PrepareContext(ctx, "SELECT name FROM threads WHERE id=? AND name IS NOT NULL AND length(name) BETWEEN 1 AND 200")
	if err != nil {
		return
	}
	defer query.Close()
	titles := map[string]string{}
	for _, e := range events {
		for _, s := range e.Sessions {
			for _, id := range []string{s.ID, s.Thread} {
				if id == "" {
					continue
				}
				title, found := titles[id]
				if !found {
					if query.QueryRowContext(ctx, id).Scan(&title) == nil && !strings.ContainsAny(title, "\r\n") {
						title = guardDisplayText(title)
					} else {
						title = ""
					}
					titles[id] = title
				}
				if title != "" {
					s.Title = title
					break
				}
			}
		}
	}
}

func guardEventAnswer(ctx context.Context, body object) (object, error) {
	key, field := text(body, "id"), text(body, "field")
	if len(body) != 2 || guardCode(key) == "" || field != "review" && field != "handoff" {
		return nil, errors.New("invalid guard answer request")
	}
	unavailable := object{"state": "unavailable"}
	db, _ := guardLedger()
	if db == nil {
		return unavailable, nil
	}
	defer db.Close()
	var exists int
	if db.QueryRowContext(ctx, "SELECT 1 FROM incidents WHERE id=?", key).Scan(&exists) != nil {
		return unavailable, nil
	}
	handoff := field == "handoff"
	var result object
	err := errGuardNoReservation
	if arc := guardReadDB(filepath.Join(root(), "guard", "events.sqlite")); arc != nil {
		defer arc.Close()
		result, err = guardResult(ctx, arc, key, handoff)
	}
	if errors.Is(err, errGuardNoReservation) {
		// Imported history predates ARC reservations. Only accept a receipt
		// recorded for this exact incident and operation, never one from the UI.
		var request string
		err = db.QueryRowContext(ctx, `SELECT json_extract(data,'$.requestId') FROM journal
   WHERE incident=? AND (event IN (?,?) OR (?='review' AND event='neon-review'))
   AND json_valid(data) AND json_type(data,'$.requestId')='text' ORDER BY seq DESC LIMIT 1`, key, field+"-state", field+"-submitted", field).Scan(&request)
		if err != nil || !guardSession.MatchString(request) {
			return unavailable, nil
		}
		result, err = guardReadRequest(ctx, request, handoff)
	}
	state := guardCode(text(result, "state"))
	if err != nil || state == "" {
		return unavailable, nil
	}
	reply := object{"state": state}
	if answer := text(result, "answer"); state == "completed" && answer != "" {
		reply["answer"] = guardDisplayText(answer)
	}
	return reply, nil
}
