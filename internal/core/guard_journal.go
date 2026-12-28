package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

var guardEmail = regexp.MustCompile(`[^\s<>@"']+@[^\s<>@"']+`)
var guardModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/+:-]{0,99}$`)
var guardDetector = regexp.MustCompile(`^[a-zA-Z0-9._-]+@[0-9.]+$`)

func guardDisplayText(value string) string {
	return guardEmail.ReplaceAllString(redactTaskOutput(value), "[REDACTED]")
}

func guardCode(value string) string {
	if !guardID.MatchString(value) || redactTaskOutput(value) != value {
		return ""
	}
	return value
}

func guardTimestamp(value any) int64 {
	if n, ok := uintValue(value); ok {
		return int64(n)
	}
	if stamp, err := time.Parse(time.RFC3339Nano, str(value)); err == nil {
		return stamp.UnixMilli()
	}
	return 0
}

// Project known scalar fields only. In particular, never copy a probe,
// sample, notification payload or review object wholesale.
func guardFields(src object, fields string) object {
	out := object{}
	for key := range strings.FieldsSeq(fields) {
		value, found := src[key]
		if !found {
			continue
		}
		switch key {
		case "at", "since", "completedAt", "started_at", "previousSample", "firstKnownAlert", "first", "last", "resetsAt":
			if at := guardTimestamp(value); at > 0 {
				out[key] = at
			}
		case "account", "control":
			if guardDigest.MatchString(str(value)) {
				out[key] = value
			}
		case "detector", "bank_version":
			if v := str(value); guardCode(v) != "" || len(v) <= 100 && guardDetector.MatchString(v) {
				out[key] = v
			}
		case "model_created", "model_completed", "requested":
			if v := str(value); guardModel.MatchString(v) && redactTaskOutput(v) == v {
				out[key] = v
			}
		default:
			switch v := value.(type) {
			case bool, json.Number, nil:
				out[key] = v
			case string:
				if guardCode(v) != "" || v == "" {
					out[key] = v
				}
			}
		}
	}
	return out
}

func guardCodes(src object, dst object, key string) {
	if values := arr(src[key]); values != nil {
		list := []string{}
		for _, v := range values {
			if code := guardCode(str(v)); code != "" {
				list = append(list, code)
			}
		}
		dst[key] = list
	}
}

func guardProbeData(data object) object {
	out := guardFields(data, "level decision requested threshold_version effort top_p_status audio_status reason source started_at elapsed_ms detector bank_version detector_cache bank_size valid expected_group_pct requested_rank cache_miss")
	guardCodes(data, out, "reasons")
	if limits := obj(data["thresholds"]); limits != nil {
		out["thresholds"] = guardFields(limits, "luna_min astra_max expected_min")
	}
	if top := arr(data["top"]); top != nil {
		ranking := []any{}
		for _, entry := range top[:min(3, len(top))] {
			pair := arr(entry)
			if len(pair) != 2 {
				continue
			}
			model := str(pair[0])
			if _, numeric := pair[1].(json.Number); numeric && guardModel.MatchString(model) && redactTaskOutput(model) == model {
				ranking = append(ranking, []any{model, pair[1]})
			}
		}
		out["top"] = ranking
	}
	probes := object{}
	for _, mode := range []string{"text", "audio"} {
		if probe := obj(field(data["probes"], mode)); probe != nil {
			probes[mode] = guardFields(probe, "created completed http_status ms temperature output_tokens service_tier model_created model_completed error")
		}
	}
	if len(probes) > 0 {
		out["probes"] = probes
	}
	return out
}

func (e *guardEvent) journalData(event string, data object) object {
	switch event {
	case "briefing":
		out := object{}
		for _, language := range []string{"en", "zh-CN"} {
			if summary := text(data, language); len(summary) > 0 && len(summary) <= 1024 && !strings.ContainsAny(summary, "\r\n") {
				out[language] = guardDisplayText(summary)
			}
		}
		return out
	case "L0":
		out := guardFields(data, "responseId phase created completed mismatch blocked rule")
		guardCodes(data, out, "prelude")
		return out
	case "L1", "L2", "L3", "L2-rescore", "L3-rescore":
		return guardProbeData(data)
	case "historical":
		out := guardFields(data, "previousSample firstKnownAlert source l0 incidentStart plan requests afterSample")
		e.Prior = guardTimestamp(out["previousSample"])
		sessions := []object{}
		for _, entry := range arr(data["sessions"]) {
			if s := e.session(text(entry, "session"), text(entry, "kind")); s != nil {
				sessions = append(sessions, guardFields(obj(entry), "session kind requests afterSample first last"))
			}
		}
		out["sessions"] = sessions
		guardCodes(data, out, "findings")
		return out
	case "route-context":
		out := object{}
		if prior := obj(data["prior"]); prior != nil {
			out["prior"] = guardFields(prior, "at id session completedAt")
			e.Prior = guardTimestamp(prior["at"])
		}
		if history := obj(data["history"]); history != nil {
			out["history"] = guardFields(history, "requests sessions since lastHour overlapping expected")
		}
		return out
	case "linked-finding":
		e.Parent = guardCode(text(data, "incident"))
		return guardFields(data, "incident scope")
	case "scope-correction":
		e.Corrected = true
		return guardFields(data, "kind reason parent")
	case "unobserved-route":
		e.session(text(data, "session"), text(data, "kind"))
		return guardFields(data, "id at session kind transport duration sampling since")
	case "arc", "healthy-route-observed", "additional-risk":
		return guardFields(data, "incident responseId verdict held matched next account elapsedMs")
	case "neon-review", "review-state", "handoff-state", "review-submitted", "handoff-submitted", "review-dispatch-error", "handoff-dispatch-error":
		out := guardFields(data, "requestId taskId turnId sessionId state decision disposition source reason")
		guardCodes(data, out, "findings")
		return out
	case "notification-sent", "notification-failed":
		return guardFields(data, "channel result reason state status")
	case "probe-start":
		out := guardFields(data, "plan control")
		windows := []object{}
		for _, entry := range arr(data["windows"]) {
			row := guardFields(obj(entry), "used remaining resetsAt")
			if name := text(entry, "name"); len(name) <= 32 && guardCode(strings.ReplaceAll(name, " ", "")) != "" {
				row["name"] = name
			}
			windows = append(windows, row)
		}
		out["windows"] = windows
		return out
	case "verdict", "disposition", "account-disabled", "account-disable-failed", "quarantine", "closed", "session-released", "incomplete", "probe-error", "probe-interrupted":
		return guardFields(data, "verdict classification scope status state reason result quarantine verified automaticRetry source account disabled released")
	}
	return object{}
}

func guardJournal(ctx context.Context, tx *sql.Tx, index map[string]*guardEvent) error {
	rows, err := tx.QueryContext(ctx, `SELECT incident,at,event,CASE WHEN length(CAST(data AS BLOB))<=262144 THEN data ELSE '{}' END FROM journal WHERE incident<>'' ORDER BY seq`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var incident, event string
		var at int64
		var raw []byte
		if err := rows.Scan(&incident, &at, &event, &raw); err != nil {
			return err
		}
		e := index[incident]
		if e == nil || guardCode(event) == "" {
			continue
		}
		var data object
		if decodeObject(raw, &data) != nil {
			data = nil
		}
		e.Journal = append(e.Journal, object{"at": at, "event": event, "data": e.journalData(event, data)})
	}
	return rows.Err()
}
