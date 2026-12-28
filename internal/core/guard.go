package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/whzxc/agent-remote-control/internal/canonjson"
	"github.com/whzxc/agent-remote-control/internal/platform"
)

const guardUsage = "arc guard hook | report | status | events | list | show <incident> | notify <incident> | resolve <incident> | review <incident> [--self-test] | result <incident> | inspect <review-receipt> | handoff <incident> [--self-test] | recovery <incident>"

var guardID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,159}$`)
var guardSession = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func openGuardSQLite(file string, options url.Values) (*sql.DB, error) {
	path := filepath.ToSlash(file)
	if path[0] != '/' {
		path = "/" + path
	}
	address := url.URL{Scheme: "file", Path: path}
	address.RawQuery = options.Encode()
	db, err := sql.Open("sqlite", address.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func openGuard(ctx context.Context) (*sql.DB, error) {
	dir := filepath.Join(root(), "guard")
	if !filepath.IsAbs(dir) {
		return nil, errors.New("expected an absolute state directory")
	}
	if err := platform.PrivateDir(dir); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "events.sqlite")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := openGuardSQLite(file, url.Values{"_pragma": {"busy_timeout(3000)"}, "_txlock": {"immediate"}})
	if err != nil {
		return nil, err
	}
	var version int
	err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	if err == nil && version == 0 {
		_, err = db.ExecContext(ctx, `
PRAGMA journal_mode=WAL;
CREATE TABLE IF NOT EXISTS observed(
 seq INTEGER PRIMARY KEY, at TEXT NOT NULL, session TEXT NOT NULL, thread TEXT NOT NULL, turn TEXT NOT NULL,
 response TEXT NOT NULL, event TEXT NOT NULL, detail TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS by_response ON observed(response) WHERE response<>'';
CREATE INDEX IF NOT EXISTS by_session ON observed(session,at);
CREATE INDEX IF NOT EXISTS by_age ON observed(at);
CREATE TABLE IF NOT EXISTS incidents(
 id TEXT PRIMARY KEY, opened TEXT NOT NULL, updated TEXT NOT NULL, verdict TEXT NOT NULL, resolved TEXT, review TEXT, handoff TEXT);
CREATE TABLE IF NOT EXISTS exposure(
 incident TEXT NOT NULL, response TEXT NOT NULL, session TEXT NOT NULL, held INTEGER NOT NULL, at TEXT NOT NULL, signal TEXT NOT NULL,
 PRIMARY KEY(incident,response,session));
CREATE INDEX IF NOT EXISTS by_exposure ON exposure(session,held);
CREATE INDEX IF NOT EXISTS pending_match ON exposure(response);
PRAGMA user_version=1;`)
	} else if err == nil && version != 1 {
		err = errors.New("unsupported guard database version")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func runGuard(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || slices.Equal(args, []string{"--help"}) {
		return outputLine(out, guardUsage)
	}
	if args[0] == "events" {
		if len(args) != 1 {
			return errors.New(guardUsage)
		}
		events, err := guardEvents(ctx)
		if err != nil {
			return err
		}
		return outputLine(out, wire(events))
	}
	db, err := openGuard(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	var result any
	switch {
	case slices.Equal(args, []string{"hook"}):
		result, err = guardHook(ctx, db, in)
	case slices.Equal(args, []string{"report"}):
		result, err = guardReport(ctx, db, in)
	case slices.Equal(args, []string{"status"}):
		result, err = guardStatus(ctx, db)
	case slices.Equal(args, []string{"list"}):
		result, err = guardList(ctx, db, "")
	case len(args) >= 2 && guardID.MatchString(args[1]):
		id := args[1]
		switch {
		case args[0] == "notify" && len(args) == 2:
			input, readErr := stdinJSON(in)
			if readErr != nil {
				return readErr
			}
			message := strings.TrimSpace(text(input, "message"))
			if message == "" || len(message) > 512 || strings.IndexFunc(message, unicode.IsControl) >= 0 {
				return errors.New("expected a short single-line notification message")
			}
			result, err = forwardRequest(ctx, "permissions/notify", http.MethodPost, object{
				"title": "Model Guard", "body": message + " · " + id[:min(8, len(id))], "guardId": id,
			})
		case args[0] == "resolve" && len(args) == 2:
			_, err = db.ExecContext(ctx, `UPDATE incidents SET resolved=coalesce(resolved,?),updated=? WHERE id=?`, now(), now(), id)
			if err == nil {
				result, err = guardShow(ctx, db, id)
			}
		case args[0] == "show" && len(args) == 2:
			result, err = guardShow(ctx, db, id)
		case (args[0] == "review" || args[0] == "handoff") && (len(args) == 2 || len(args) == 3 && args[2] == "--self-test"):
			result, err = guardDispatch(ctx, db, id, args[0] == "handoff", len(args) == 3)
		case (args[0] == "result" || args[0] == "recovery") && len(args) == 2:
			result, err = guardResult(ctx, db, id, args[0] == "recovery")
		case args[0] == "inspect" && len(args) == 2 && guardSession.MatchString(id):
			result, err = guardReadRequest(ctx, id, false)
		default:
			return errors.New(guardUsage)
		}
	default:
		return errors.New(guardUsage)
	}
	if err != nil {
		return err
	}
	return outputLine(out, wire(result))
}

func guardHook(ctx context.Context, db *sql.DB, in io.Reader) (object, error) {
	// Tool arguments, transcripts, command output and prompts never enter the journal.
	data, err := io.ReadAll(io.LimitReader(in, 32<<20))
	if err != nil {
		return nil, err
	}
	var h struct {
		Session  string          `json:"session_id"`
		Thread   string          `json:"thread_id"`
		Turn     string          `json:"turn_id"`
		Event    string          `json:"hook_event_name"`
		Agent    string          `json:"agent_id"`
		Response string          `json:"response_id"`
		Request  string          `json:"request_id"`
		Attempt  int             `json:"attempt_number"`
		Tool     string          `json:"tool_name"`
		Cwd      string          `json:"cwd"`
		Input    json.RawMessage `json:"tool_input"`
		ToolID   string          `json:"tool_use_id"`
		Status   string          `json:"status"`
		Kind     string          `json:"kind"`
		Model    string          `json:"model"`
	}
	if canonjson.Unmarshal(data, &h) != nil || !guardSession.MatchString(h.Session) {
		return nil, errors.New("invalid Codex hook input")
	}
	if !slices.Contains([]string{"PreModelRequest", "PostModelRequest", "PreToolUse", "PostToolUse", "SubagentStart", "SubagentStop", "Stop", "Interrupt", "PreCompact", "PostCompact", "SessionStart", "UserPromptSubmit"}, h.Event) {
		return object{}, nil
	}
	if h.Event != "PostModelRequest" || !guardID.MatchString(h.Response) {
		h.Response = ""
	}
	detail := object{}
	for k, v := range map[string]string{"agent": h.Agent, "request": h.Request, "tool": h.Tool, "toolId": h.ToolID, "status": h.Status, "kind": h.Kind, "model": h.Model} {
		if guardID.MatchString(v) {
			detail[k] = v
		}
	}
	if h.Attempt > 0 {
		detail["attempt"] = h.Attempt
	}
	if !guardSession.MatchString(h.Thread) {
		h.Thread = ""
	}
	if !guardID.MatchString(h.Turn) {
		h.Turn = ""
	}
	var ticket guardReadTicket
	if h.Event == "PreToolUse" && h.Tool == "Bash" && h.Turn != "" && h.Model == "gpt-6.3-astra" && h.Agent == "" {
		var input object
		if canonjson.Unmarshal(h.Input, &input) == nil {
			command := text(input, "command")
			if key := guardRunKey(h.Cwd, command); key != "" {
				detail["runKey"] = key
				if len(input) == 1 && guardRead.MatchString(command) {
					ticket = guardEvidenceTicket(ctx, db, h.Session, h.Turn, key)
					ticket.command = command
				}
			}
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var hold string
	if h.Event == "PreToolUse" {
		err = tx.QueryRowContext(ctx, `SELECT incident FROM exposure e JOIN incidents i ON e.incident=i.id WHERE session=? AND held=1 AND resolved IS NULL LIMIT 1`, h.Session).Scan(&hold)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if hold != "" {
			if ticket.valid(ctx, tx, hold) && guardReadPath(h.Cwd, ticket.command) {
				detail["evidenceRead"] = hold
				detail["routeResponse"] = ticket.response
				hold = ""
			} else {
				detail["blockedBy"] = hold
			}
		}
	}
	r, err := tx.ExecContext(ctx, `INSERT INTO observed(at,session,thread,turn,response,event,detail) VALUES(?,?,?,?,?,?,?)`, now(), h.Session, h.Thread, h.Turn, h.Response, h.Event, wire(detail))
	if err != nil {
		return nil, err
	}
	if h.Response != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO exposure SELECT incident,response,?,held,at,signal FROM exposure WHERE response=? AND session=''
 ON CONFLICT(incident,response,session) DO UPDATE SET held=max(held,excluded.held),at=min(at,excluded.at)`, h.Session, h.Response)
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM exposure WHERE response=? AND session=''", h.Response); err != nil {
			return nil, err
		}
	}
	if n, _ := r.LastInsertId(); n%512 == 0 {
		_, err = tx.ExecContext(ctx, `DELETE FROM observed WHERE seq IN (
  SELECT seq FROM observed o WHERE at<? AND NOT EXISTS (SELECT 1 FROM exposure e JOIN incidents i ON e.incident=i.id WHERE e.session=o.session AND o.at>=e.at AND (i.resolved IS NULL OR o.at<=i.resolved)) LIMIT 2048)`, time.Now().UTC().AddDate(0, 0, -14).Format(time.RFC3339))
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if hold != "" {
		reason := fmt.Sprintf("Model Guard incident %s holds this session. No writes, network, delegation or compound commands. For read-only analysis after a verified account switch, retry only a previously authorized evidence read as /bin/cat /absolute/workspace/runs/project/run/file.json or /usr/bin/tail -n 50 /absolute/workspace/runs/project/run/file.log (one file per call, no shell syntax). If denied again, stop and report missing evidence. Do not infer a failed result from a blocked read.", hold)
		return object{"hookSpecificOutput": object{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}}, nil
	}
	return object{}, nil
}

func guardSignal(body object) object {
	signal := object{}
	if phase := text(body, "phase"); slices.Contains([]string{"created", "completed", "callback", "json"}, phase) {
		signal["phase"] = phase
	}
	for _, field := range []string{"created", "completed"} {
		if raw, ok := body[field].(json.Number); ok {
			if number, err := raw.Float64(); err == nil && number >= 0 && number <= 1 {
				signal[field] = number
			}
		}
	}
	if raw := text(body, "previous"); raw != "" {
		if previous, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			signal["previous"] = previous.UTC().Format(time.RFC3339Nano)
		}
	}
	return signal
}

func guardReport(ctx context.Context, db *sql.DB, in io.Reader) (object, error) {
	body, err := stdinJSON(in)
	if err != nil {
		return nil, err
	}
	id, response, session := text(body, "id"), text(body, "responseId"), text(body, "session")
	verdict, at := text(body, "verdict"), text(body, "at")
	if !guardID.MatchString(id) || (response == "" && session == "") || response != "" && !guardID.MatchString(response) || session != "" && !guardSession.MatchString(session) ||
		!slices.Contains([]string{"pending", "confirmed", "suspect", "clear", "inconclusive"}, verdict) {
		return nil, errors.New("invalid guard report")
	}
	start, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, errors.New("expected an RFC3339 observation time")
	}
	at = start.UTC().Format("2006-01-02T15:04:05.000Z")
	held, ok := body["hold"].(bool)
	if !ok {
		return nil, errors.New("hold must be a boolean")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	change, err := tx.ExecContext(ctx, `INSERT INTO incidents(id,opened,updated,verdict) VALUES(?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET opened=min(opened,excluded.opened),updated=excluded.updated,
 verdict=CASE WHEN excluded.verdict='pending' THEN verdict ELSE excluded.verdict END WHERE resolved IS NULL`, id, at, now(), verdict)
	if err != nil {
		return nil, err
	}
	if n, _ := change.RowsAffected(); n == 0 {
		return nil, errors.New("incident already resolved")
	}
	if response != "" {
		var native string
		err = tx.QueryRowContext(ctx, `SELECT session FROM observed WHERE response=? AND response<>'' LIMIT 1`, response).Scan(&native)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if native != "" && session != "" && session != native {
			return nil, errors.New("response and session disagree")
		}
		if native != "" {
			session = native
		}
		if session != "" {
			if _, err = tx.ExecContext(ctx, "DELETE FROM exposure WHERE incident=? AND response=? AND session=''", id, response); err != nil {
				return nil, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO exposure VALUES(?,?,?,?,?,?)
 ON CONFLICT(incident,response,session) DO UPDATE SET held=max(held,excluded.held),at=min(at,excluded.at),
 signal=CASE WHEN excluded.signal='{}' THEN signal ELSE excluded.signal END`, id, response, session, held, at, wire(guardSignal(body)))
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return guardShow(ctx, db, id)
}

func guardStatus(ctx context.Context, db *sql.DB) (object, error) {
	var last, model, tool string
	var total, open, held int
	err := db.QueryRowContext(ctx, `SELECT coalesce(max(at),''),coalesce(max(at) FILTER(WHERE event='PostModelRequest'),''),coalesce(max(at) FILTER(WHERE event='PreToolUse'),''),count(*) FROM observed`).Scan(&last, &model, &tool, &total)
	if err != nil {
		return nil, err
	}
	err = db.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE EXISTS(SELECT 1 FROM exposure e WHERE e.incident=i.id AND e.held=1 AND e.session<>'')) FROM incidents i WHERE resolved IS NULL`).Scan(&open, &held)
	return object{"lastHook": last, "lastModelHook": model, "lastToolHook": tool, "events": total, "open": open, "heldIncidents": held}, err
}

func guardList(ctx context.Context, db *sql.DB, id string) ([]object, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,opened,updated,verdict,coalesce(resolved,''),coalesce(review,''),coalesce(handoff,'') FROM incidents WHERE ?='' OR id=? ORDER BY updated DESC LIMIT 100`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []object{}
	for rows.Next() {
		var key, opened, updated, verdict, resolved, review, handoff string
		if err := rows.Scan(&key, &opened, &updated, &verdict, &resolved, &review, &handoff); err != nil {
			return nil, err
		}
		row := object{"id": key, "at": opened, "updated": updated, "verdict": verdict}
		if resolved != "" {
			row["resolved"] = resolved
		}
		if review != "" {
			row["review"] = review
		}
		if handoff != "" {
			row["handoff"] = handoff
		}
		list = append(list, row)
	}
	return list, rows.Err()
}

func guardShow(ctx context.Context, db *sql.DB, id string) (object, error) {
	list, err := guardList(ctx, db, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("unknown guard incident")
	}
	result := list[0]
	rows, err := db.QueryContext(ctx, `SELECT e.session,e.response,e.held,e.at,e.signal,
 coalesce((SELECT thread FROM observed WHERE response=e.response AND response<>'' AND session=e.session LIMIT 1),''),
 coalesce((SELECT turn FROM observed WHERE response=e.response AND response<>'' AND session=e.session LIMIT 1),'')
 FROM exposure e WHERE incident=? AND (session<>'' OR NOT EXISTS (SELECT 1 FROM exposure x WHERE x.incident=e.incident AND x.response=e.response AND x.session<>'')) ORDER BY at LIMIT 101`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	exposures := []object{}
	for rows.Next() {
		var session, response, at, thread, turn, raw string
		var held bool
		if err := rows.Scan(&session, &response, &held, &at, &raw, &thread, &turn); err != nil {
			return nil, err
		}
		var signal object
		if err := canonjson.Unmarshal([]byte(raw), &signal); err != nil {
			return nil, err
		}
		exposures = append(exposures, object{"session": session, "responseId": response, "hold": held && result["resolved"] == nil, "at": at, "thread": thread, "turn": turn, "signal": signal})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	result["exposures"] = exposures
	result["writerStopped"] = guardStopped(ctx, db, id) == nil
	result["truncated"] = len(exposures) > 100
	tools := []object{}
	rows, err = db.QueryContext(ctx, `SELECT session,turn,at,event,detail FROM observed o WHERE session IN
 (SELECT session FROM exposure WHERE incident=? AND session<>'') AND at>=?
 AND event IN ('PreToolUse','PostToolUse','Interrupt','Stop') AND EXISTS (
 SELECT 1 FROM exposure e JOIN incidents i ON i.id=e.incident WHERE e.incident=? AND e.session=o.session AND o.at>=e.at AND (i.resolved IS NULL OR o.at<=i.resolved)) ORDER BY seq DESC LIMIT 101`, id, result["at"], id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var session, turn, at, event, raw string
		if err := rows.Scan(&session, &turn, &at, &event, &raw); err != nil {
			return nil, err
		}
		var detail object
		if err := canonjson.Unmarshal([]byte(raw), &detail); err != nil {
			return nil, err
		}
		delete(detail, "runKey")
		tools = append(tools, object{"session": session, "turn": turn, "at": at, "event": event, "detail": detail})
	}
	result["recentTools"] = tools
	result["truncated"] = result["truncated"] == true || len(tools) > 100
	return result, rows.Err()
}
