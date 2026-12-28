package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/whzxc/agent-remote-control/internal/platform"
)

// Remember only the task-local directory fingerprint, never the command or path.
var guardRun = regexp.MustCompile(`(?:^|[ /"'])(runs/[a-zA-Z0-9_-]+/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*)(?:$|[/ "';])`)
var guardRead = regexp.MustCompile(`^(?:/bin/cat|/usr/bin/(?:head|tail) -n [1-9][0-9]{0,2}) (/[a-zA-Z0-9_./-]+\.(?:log|json|jsonl|csv|txt|tsv))$`)

func guardRunKey(cwd, command string) string {
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || !strings.Contains(command, "runs/") {
		return ""
	}
	match := guardRun.FindStringSubmatch(command)
	if match == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(filepath.Join(cwd, match[1])))
	return hex.EncodeToString(sum[:])
}

func guardReadPath(cwd, command string) bool {
	match := guardRead.FindStringSubmatch(command)
	if match == nil || cwd == "/" || !strings.HasPrefix(match[1], filepath.Join(cwd, "runs")+"/") || filepath.Clean(match[1]) != match[1] || strings.Contains(match[1], "/.") {
		return false
	}
	target := match[1]
	real, err := filepath.EvalSymlinks(target)
	if err != nil || real != target {
		return false
	}
	file, err := platform.OpenNativeHistory(target)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	return err == nil && info.Size() <= 4<<20
}

type guardReadTicket struct {
	incident, session, turn, run, response, command string
	pre                                             int64
}

// A held tool can arrive just before PostModelRequest. Correlate the unique
// completed gateway request to the current native request, never to a previous
// good sample. Wait outside the ARC write transaction for the local log tailer.
func guardEvidenceTicket(ctx context.Context, db *sql.DB, session, turn, run string) guardReadTicket {
	var ticket guardReadTicket
	var at, response string
	err := db.QueryRowContext(ctx, `SELECT e.incident,e.response,p.seq,p.at FROM exposure e JOIN incidents i ON i.id=e.incident
 JOIN observed p ON p.seq=(SELECT max(seq) FROM observed WHERE session=e.session AND event='PreModelRequest')
 WHERE e.session=? AND e.held=1 AND i.resolved IS NULL AND p.turn=? AND p.at>e.at AND json_extract(p.detail,'$.kind')='sampling' AND json_extract(p.detail,'$.model')='gpt-6.3-astra' AND e.response<>''`, session, turn).Scan(&ticket.incident, &response, &ticket.pre, &at)
	if err != nil {
		return guardReadTicket{}
	}
	start := guardTimestamp(at)
	nowMs := time.Now().UnixMilli()
	if start <= 0 || start > nowMs || nowMs-start > 120000 {
		return guardReadTicket{}
	}
	ctx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	for {
		// A dormant ledger may have been opened immutable before the
		// worker created its first WAL. Reopen on each bounded retry.
		ledger, _ := guardLedger()
		if ledger == nil {
			return guardReadTicket{}
		}
		var candidate string
		err = ledger.QueryRowContext(ctx, `SELECT r.id FROM routes r JOIN signals s ON s.id=r.id AND s.session=r.session
 JOIN incidents i ON i.id=? JOIN alerts a ON a.incident=i.id AND a.session=r.session AND a.id=?
 WHERE r.session=? AND r.at>=? AND r.at<=? AND r.kind='main' AND r.served='gpt-6.3-astra'
 AND s.success=1 AND s.explicit=0 AND s.completed=1 AND s.at>=r.at AND s.at<=?
 AND i.account<>'' AND r.account<>'' AND r.account<>i.account AND i.quarantine='configured'
 AND NOT EXISTS (SELECT 1 FROM journal WHERE incident=i.id AND event='additional-risk')
 AND i.closed IS NULL AND i.released IS NULL AND i.handoff IS NULL AND i.review IS NULL
 AND i.verdict IN ('pending','confirmed') AND a.mismatch='' AND a.blocked=0 AND a.observe=0
 AND NOT EXISTS (SELECT 1 FROM incidents WHERE account=r.account AND closed IS NULL)
 AND NOT EXISTS (SELECT 1 FROM alerts WHERE id=r.id)
 AND NOT EXISTS (SELECT 1 FROM gaps WHERE id=r.id)
 AND NOT EXISTS (SELECT 1 FROM risks WHERE id=r.id OR incident=i.id)
 AND NOT EXISTS (SELECT 1 FROM routes WHERE session=r.session AND at>=? AND id<>r.id)
 AND EXISTS (SELECT 1 FROM health WHERE name='heartbeat' AND CAST(value AS INTEGER)>=?)`,
			ticket.incident, response, session, start, start+5000, time.Now().UnixMilli(), start, nowMs-30000).Scan(&candidate)
		ledger.Close()
		if err == nil {
			ticket.session, ticket.turn, ticket.run, ticket.response = session, turn, run, candidate
			return ticket
		}
		if err != sql.ErrNoRows {
			return guardReadTicket{}
		}
		select {
		case <-ctx.Done():
			return guardReadTicket{}
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (t guardReadTicket) valid(ctx context.Context, tx *sql.Tx, hold string) bool {
	if hold == "" || t.incident != hold || t.response == "" {
		return false
	}
	var ok int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM exposure e JOIN incidents i ON i.id=e.incident
 JOIN observed o ON o.session=e.session AND o.response=e.response AND o.event='PostModelRequest'
 WHERE e.incident=? AND e.session=? AND e.held=1 AND o.turn=? AND o.seq<? AND i.resolved IS NULL AND i.handoff IS NULL AND i.review IS NULL
 AND (SELECT count(*) FROM exposure WHERE incident=e.incident)=1
 AND NOT EXISTS (SELECT 1 FROM exposure x JOIN incidents y ON x.incident=y.id WHERE x.session=e.session AND x.held=1 AND y.resolved IS NULL AND x.incident<>e.incident)
 AND EXISTS (SELECT 1 FROM observed WHERE session=e.session AND turn=o.turn AND event='PreToolUse' AND at<e.at AND json_extract(detail,'$.runKey')=? AND json_extract(detail,'$.blockedBy') IS NULL)
 AND NOT EXISTS (SELECT 1 FROM observed WHERE session=e.session AND seq>? AND (event='PreModelRequest' OR (event='PostModelRequest' AND (response<>? OR turn<>o.turn))))
 AND NOT EXISTS (SELECT 1 FROM observed WHERE session=e.session AND at>=e.at AND (turn<>o.turn OR event IN ('Stop','Interrupt') OR
 (event='PreToolUse' AND json_extract(detail,'$.blockedBy') IS NULL AND json_extract(detail,'$.evidenceRead') IS NULL)))
 AND (SELECT count(*) FROM observed WHERE session=e.session AND at>=e.at AND event='PreToolUse' AND json_extract(detail,'$.evidenceRead') IS NOT NULL)<8`,
		t.incident, t.session, t.turn, t.pre, t.run, t.pre, t.response).Scan(&ok)
	return err == nil && ok == 1
}
