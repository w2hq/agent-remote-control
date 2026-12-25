package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

const antigravityDesktopProtocol = "antigravity-agentapi"

func resolveWindowsAgentAPIWrapper(path string) string {
	if operatingSystem != "windows" {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".bat" && ext != ".cmd" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 4096 {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "@echo") || strings.HasPrefix(strings.ToLower(trimmed), "rem ") {
			continue
		}
		var candidate, rest string
		if strings.HasPrefix(trimmed, "\"") {
			if end := strings.IndexByte(trimmed[1:], '"'); end > 0 {
				candidate = trimmed[1 : 1+end]
				rest = strings.TrimSpace(trimmed[2+end:])
			}
		} else if fields := strings.Fields(trimmed); len(fields) >= 2 {
			candidate = fields[0]
			rest = strings.Join(fields[1:], " ")
		}
		if candidate == "" || !filepath.IsAbs(candidate) || !strings.EqualFold(filepath.Ext(candidate), ".exe") {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(rest), "agentapi") {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}

func antigravityAgentAPIBinary() string {
	if path, found := os.LookupEnv("ARC_ANTIGRAVITY_AGENTAPI"); found {
		resolved := discoverAgentExecutable(path)
		if exe := resolveWindowsAgentAPIWrapper(resolved); exe != "" {
			return exe
		}
		return resolved
	}
	home, homeErr := os.UserHomeDir()
	if operatingSystem == "windows" {
		var wrapper string
		if homeErr == nil {
			base := filepath.Join(home, ".gemini", "antigravity", "bin", "agentapi")
			if exe := discoverAgentExecutable(base + ".exe"); exe != "" {
				return exe
			}
			wrapper = discoverAgentExecutable(base)
			if exe := resolveWindowsAgentAPIWrapper(wrapper); exe != "" {
				return exe
			}
		}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			if path := discoverAgentExecutable(filepath.Join(local, "Programs", "antigravity", "resources", "bin", "language_server.exe")); path != "" {
				return path
			}
		}
		if wrapper != "" {
			return wrapper
		}
		return discoverAgentExecutable("agentapi")
	}
	if homeErr == nil {
		if path := discoverAgentExecutable(filepath.Join(home, ".gemini", "antigravity", "bin", "agentapi")); path != "" {
			return path
		}
	}
	if path := discoverAgentExecutable("/Applications/Antigravity.app/Contents/Resources/bin/language_server"); path != "" {
		return path
	}
	return discoverAgentExecutable("agentapi")
}

func antigravityAgentAPI(binary string) bool {
	if binary == "" {
		return false
	}
	stem := strings.TrimSuffix(filepath.Base(binary), filepath.Ext(binary))
	return stem == "agentapi" || stem == "language_server" ||
		binary == os.Getenv("ARC_ANTIGRAVITY_AGENTAPI") || binary == antigravityAgentAPIBinary()
}

func antigravityEnvWithOverrides(base []string, overrides map[string]string) []string {
	matchKey := func(a, b string) bool {
		if operatingSystem == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	env := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		key, _, hasEq := strings.Cut(entry, "=")
		replaced := false
		if hasEq {
			for k := range overrides {
				if matchKey(key, k) {
					replaced = true
					break
				}
			}
		}
		if !replaced {
			env = append(env, entry)
		}
	}
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env
}

func antigravityLiveDaemonEnvs() []map[string]string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	seen := map[string]bool{}
	var envs []map[string]string
	for _, record := range antigravityDaemonRecords(home) {
		if record.httpPort == 0 {
			continue
		}
		addr := fmt.Sprintf("127.0.0.1:%d", record.httpPort)
		key := addr + "\x00" + record.csrf
		if seen[key] {
			continue
		}
		seen[key] = true
		envs = append(envs, map[string]string{
			"ANTIGRAVITY_LS_ADDRESS": addr,
			"ANTIGRAVITY_CSRF_TOKEN": record.csrf,
		})
	}
	return envs
}

func antigravityErrorDetail(output, stderr []byte) string {
	var parsed object
	if len(output) > 0 && decodeObject(output, &parsed) == nil {
		if msg := strings.TrimSpace(text(parsed, "error")); msg != "" {
			return msg
		}
		if msg := strings.TrimSpace(text(parsed["response"], "error")); msg != "" {
			return msg
		}
		if parsed["error"] != nil || field(parsed["response"], "error") != nil {
			return wire(parsed)
		}
	}
	if msg := strings.TrimSpace(decodeCommandOutput(stderr)); msg != "" {
		return msg
	}
	return strings.TrimSpace(decodeCommandOutput(output))
}

func antigravityMetadataNotFound(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "not found") || strings.Contains(lower, "not_found") || strings.Contains(lower, "notfound")
}

func antigravityCallOnce(ctx context.Context, binary string, extra map[string]string, args ...string) (object, error) {
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	callArgs := args
	if strings.TrimSuffix(filepath.Base(binary), filepath.Ext(binary)) == "language_server" {
		callArgs = append([]string{"agentapi"}, args...)
	}
	command := nativeCommand(wait, binary, callArgs...)
	overrides := map[string]string{
		"PATH": strings.Join(nativeAgentSearchPaths(), string(os.PathListSeparator)),
	}
	for k, v := range extra {
		overrides[k] = v
	}
	command.Env = antigravityEnvWithOverrides(command.Environ(), overrides)
	if err := applyNativeAgentProxy(wait, command); err != nil {
		return nil, err
	}
	output, err := command.Output()
	if errors.Is(wait.Err(), context.DeadlineExceeded) {
		return nil, errors.New("ANTIGRAVITY_AGENTAPI_TIMEOUT")
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if detail := antigravityErrorDetail(output, exit.Stderr); detail != "" {
				return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_FAILED: %s", detail)
			}
		}
		return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_FAILED: %w", err)
	}
	var response object
	if err := decodeObject(output, &response); err != nil {
		if detail := antigravityErrorDetail(output, nil); detail != "" {
			return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_INVALID_RESPONSE: %w: %s", err, detail)
		}
		return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_INVALID_RESPONSE: %w", err)
	}
	if response["error"] != nil || field(response["response"], "error") != nil {
		return nil, errors.New("ANTIGRAVITY_AGENTAPI_FAILED: " + wire(response))
	}
	return response, nil
}

func cleanAntigravityLauncherEnv() {
	if os.Getenv("ARC_ANTIGRAVITY_AGENTAPI") != "" {
		return
	}
	_ = os.Unsetenv("ANTIGRAVITY_LS_ADDRESS")
	_ = os.Unsetenv("ANTIGRAVITY_CSRF_TOKEN")
}

func antigravityDaemonCandidates() []map[string]string {
	candidates := antigravityLiveDaemonEnvs()
	address := strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS"))
	token := os.Getenv("ANTIGRAVITY_CSRF_TOKEN")
	if len(candidates) == 0 {
		return append(candidates, nil)
	}
	if address != "" {
		for _, candidate := range candidates {
			if candidate["ANTIGRAVITY_LS_ADDRESS"] == address && candidate["ANTIGRAVITY_CSRF_TOKEN"] == token {
				return candidates
			}
		}
		return append(candidates, nil)
	}
	return candidates
}

func antigravityCall(ctx context.Context, binary string, args ...string) (object, error) {
	var failures error
	for _, env := range antigravityDaemonCandidates() {
		response, err := antigravityCallOnce(ctx, binary, env, args...)
		if err == nil {
			return response, nil
		}
		if ctx.Err() != nil || !localNotificationTransportFailure(err) {
			return nil, errors.Join(failures, err)
		}
		failures = errors.Join(failures, err)
	}
	return nil, failures
}

func antigravityMetadata(ctx context.Context, binary, session string, env map[string]string) error {
	result, err := antigravityCallOnce(ctx, binary, env, "get-conversation-metadata", session)
	if err != nil {
		if antigravityMetadataNotFound(err) && !localNotificationTransportFailure(err) {
			return fmt.Errorf("CLAUDE_SESSION_NOT_FOUND: %w", err)
		}
		return err
	}
	item := obj(field(result["response"], "conversationMetadata"))
	if obj(item["metadata"]) == nil {
		return errors.New("CLAUDE_SESSION_NOT_FOUND: Antigravity conversation metadata missing")
	}
	return nil
}

func antigravitySend(ctx context.Context, binary, session, body string, notification bool) (object, error) {
	if _, err := uuid.Parse(session); err != nil {
		return nil, errors.New("INVALID_ANTIGRAVITY_SESSION")
	}
	args := []string{"send-message"}
	if notification {
		args = append(args, "--title=ARC Notification")
	}
	var failures error
	for _, env := range antigravityDaemonCandidates() {
		if err := antigravityMetadata(ctx, binary, session, env); err != nil {
			failures = errors.Join(failures, err)
			if ctx.Err() != nil {
				return nil, failures
			}
			continue
		}
		result, err := antigravityCallOnce(ctx, binary, env, append(args, session, body)...)
		if err != nil {
			return nil, err
		}
		if field(field(result["response"], "sendMessage"), "recipientId") != session {
			return nil, errors.New("ANTIGRAVITY_RECIPIENT_MISMATCH")
		}
		return result, nil
	}
	return nil, failures
}

type antigravityServiceEndpoint struct {
	scheme  string
	address string
	csrf    string
}

func antigravityLoopbackAddress(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	host, port, err := net.SplitHostPort(trimmed)
	if err != nil || port == "" {
		return "", false
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return net.JoinHostPort(host, port), true
	default:
		return "", false
	}
}

func antigravityServiceEndpoints() []antigravityServiceEndpoint {
	var endpoints []antigravityServiceEndpoint
	seen := map[string]bool{}
	add := func(scheme, address, csrf string) {
		csrf = strings.TrimSpace(csrf)
		if scheme == "" || address == "" || csrf == "" {
			return
		}
		key := scheme + "\x00" + address + "\x00" + csrf
		if !seen[key] {
			seen[key] = true
			endpoints = append(endpoints, antigravityServiceEndpoint{scheme: scheme, address: address, csrf: csrf})
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, record := range antigravityDaemonRecords(home) {
			if record.httpPort != 0 {
				add("http", fmt.Sprintf("127.0.0.1:%d", record.httpPort), record.csrf)
			}
			if record.httpsPort != 0 {
				add("https", fmt.Sprintf("127.0.0.1:%d", record.httpsPort), record.csrf)
			}
		}
	}
	if addr, ok := antigravityLoopbackAddress(os.Getenv("ANTIGRAVITY_LS_ADDRESS")); ok {
		add("http", addr, os.Getenv("ANTIGRAVITY_CSRF_TOKEN"))
	}
	return endpoints
}

func newAntigravityLoopbackClient(timeout time.Duration) *http.Client {
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	return &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func antigravityConversationServiceOnce(ctx context.Context, client *http.Client, ep antigravityServiceEndpoint, method string, payload object) (object, int, error) {
	target := fmt.Sprintf("%s://%s/product.v1.ConversationService/%s", ep.scheme, ep.address, method)
	body := []byte("{}")
	if payload != nil {
		body = []byte(wire(payload))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("x-antigravity-csrf-token", ep.csrf)
	req.Header.Set("x-codeium-csrf-token", ep.csrf)
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(antigravityErrorDetail(raw, nil))
		if detail == "" {
			detail = resp.Status
		}
		return nil, resp.StatusCode, fmt.Errorf("ANTIGRAVITY_CONVERSATION_SERVICE_HTTP_%d: %s", resp.StatusCode, detail)
	}
	var parsed object
	if err := decodeObject(raw, &parsed); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("ANTIGRAVITY_CONVERSATION_SERVICE_INVALID_RESPONSE: %w", err)
	}
	return parsed, resp.StatusCode, nil
}

func isNativeChildPath(child, parent string) bool {
	if child == "" || parent == "" {
		return false
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func resolveAntigravityProjectIDFromDB(ctx context.Context, path, targetCWD string) string {
	before, err := readStamp(path)
	if err != nil || before == nil {
		return ""
	}
	walPath := path + "-wal"
	walBefore, err := readStamp(walPath)
	if err != nil {
		return ""
	}
	source := path
	immutable := "immutable=1"
	if walBefore != nil && walBefore.Length != 0 {
		dir, err := os.MkdirTemp("", "arc-antigravity-proj-")
		if err != nil {
			return ""
		}
		defer os.RemoveAll(dir)
		source, immutable = filepath.Join(dir, "summaries.db"), ""
		for _, pair := range [][2]string{{path, source}, {walPath, source + "-wal"}} {
			if err := copyNativeSummary(pair[0], pair[1]); err != nil {
				return ""
			}
		}
	}
	location := filepath.ToSlash(source)
	if !strings.HasPrefix(location, "/") {
		location = "/" + location
	}
	uri := url.URL{Scheme: "file", Path: location, RawQuery: "mode=ro&" + immutable}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return ""
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx,
		"SELECT project_id, workspace_uris FROM conversation_summaries WHERE project_id != '' AND project_id != 'outside-of-project' ORDER BY last_modified_time DESC LIMIT 200")
	if err != nil {
		return ""
	}
	defer rows.Close()
	bestProject := ""
	bestLen := -1
	for rows.Next() {
		var projectID, workspaceRaw sql.NullString
		if rows.Scan(&projectID, &workspaceRaw) != nil {
			continue
		}
		pid := strings.TrimSpace(projectID.String)
		if pid == "" {
			continue
		}
		var uris []string
		if unmarshalJSON([]byte(workspaceRaw.String), &uris) != nil {
			continue
		}
		for _, rawURI := range uris {
			parsed, err := url.Parse(rawURI)
			if err != nil || parsed.Scheme != "file" || (parsed.Host != "" && parsed.Host != "localhost") {
				continue
			}
			localPath := parsed.Path
			if operatingSystem == "windows" && len(localPath) >= 3 && localPath[2] == ':' {
				localPath = localPath[1:]
			}
			wsPath := cleanNativePath(filepath.FromSlash(localPath))
			if wsPath == "" {
				continue
			}
			if sameNativePath(targetCWD, wsPath) {
				return pid
			}
			if isNativeChildPath(targetCWD, wsPath) && len(wsPath) > bestLen {
				bestLen = len(wsPath)
				bestProject = pid
			}
		}
	}
	return bestProject
}

func resolveAntigravityProjectID(ctx context.Context, cwd string) string {
	target := cleanNativePath(cwd)
	if target == "" {
		return ""
	}
	for _, rootDir := range antigravityConversationRoots() {
		if projectID := resolveAntigravityProjectIDFromDB(ctx, filepath.Join(rootDir, "conversation_summaries.db"), target); projectID != "" {
			return projectID
		}
	}
	return ""
}

func readAntigravityTranscriptTurnState(ctx context.Context, session string) (users int, lastReply string, hasError bool, errorMsg string) {
	if _, err := uuid.Parse(session); err != nil {
		return 0, "", false, ""
	}
	for _, rootDir := range antigravityConversationRoots() {
		file := filepath.Join(rootDir, "brain", session, filepath.FromSlash(antigravityTranscript))
		if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
			continue
		}
		_, err := scanAntigravityTranscript(ctx, file, func(step object) {
			switch step["type"] {
			case "USER_INPUT":
				users++
				lastReply = ""
				hasError = false
				errorMsg = ""
			case "PLANNER_RESPONSE":
				content := antigravityNativeText(step)
				if content != "" {
					lastReply = content
				}
				switch step["status"] {
				case "ERROR", "FAILED":
					hasError = true
					if content != "" {
						errorMsg = content
					} else {
						errorMsg = "ANTIGRAVITY_PLANNER_FAILED"
					}
				}
			}
		})
		if err == nil {
			return users, lastReply, hasError, errorMsg
		}
	}
	return 0, "", false, ""
}

func findAntigravitySessionEndpoint(ctx context.Context, client *http.Client, session string, candidates []antigravityServiceEndpoint) (antigravityServiceEndpoint, object, bool) {
	for _, ep := range candidates {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		res, _, err := antigravityConversationServiceOnce(callCtx, client, ep, "GetConversation", object{"conversationId": session})
		cancel()
		if err == nil {
			conv := obj(firstTaskValue(res["conversation"], res))
			if text(conv, "id") == session || conv != nil {
				return ep, conv, true
			}
		}
	}
	return antigravityServiceEndpoint{}, nil, false
}

func recordAntigravityDesktopTurnCheckpoint(task object, turn string) {
	checkpoint := clone(obj(task["_turnLifecycle"]))
	if checkpoint == nil || turn == "" {
		return
	}
	tracking := dispatchSetSection(task, "tracking")
	lifecycles := dispatchSetSection(tracking, "turnLifecycles")
	lifecycles[turn] = checkpoint
}

func submitAntigravityDesktop(ctx context.Context, r operationRequest, row, task object, binary string) (object, error) {
	options := obj(field(task["configured"], "options"))
	if text(options, "effort") != "" || nonemptyTaskText(text(options, "mode"), "accept-edits") != "accept-edits" {
		return nil, errors.New("UNSUPPORTED_DISPATCH_CONFIGURATION: agentapi supports model selection on create; effort and mode require agy")
	}
	taskID, session := text(task, "taskId"), text(task, "sessionId")
	args := obj(row["arguments"])
	prompt := text(args, "prompt")
	endpoints := antigravityServiceEndpoints()
	client := newAntigravityLoopbackClient(30 * time.Second)
	defer client.CloseIdleConnections()

	if prompt == "" && session == "" {
		createBody := object{}
		if projectID := resolveAntigravityProjectID(ctx, text(task, "cwd")); projectID != "" {
			createBody["projectId"] = projectID
		}
		if title := strings.TrimSpace(text(task, "title")); title != "" {
			createBody["title"] = title
		}
		if model := strings.TrimSpace(text(task["configured"], "model")); model != "" {
			createBody["model"] = model
		}
		for _, ep := range endpoints {
			res, _, err := antigravityConversationServiceOnce(ctx, client, ep, "CreateConversation", createBody)
			if err != nil {
				continue
			}
			conv := obj(firstTaskValue(res["conversation"], res))
			if createdID := text(conv, "id"); uuid.Validate(createdID) == nil {
				task["sessionId"], task["runtimeSource"], task["agentapiBinary"] = createdID, antigravityDesktopProtocol, binary
				task["processState"], task["status"], task["updatedAt"] = "idle", "idle", now()
				task["metadata"] = nativeAntigravityFacts(ctx, task, "agentapi")
				if err := saveNativeAgentTask(task); err != nil {
					return nil, err
				}
				state := clone(task)
				state["submitted"] = false
				return state, nil
			}
		}
	}

	turn := id()
	row["turnId"] = turn
	if err := agentReceiptCheckpoint(ctx, row, "submitting"); err != nil {
		return nil, err
	}
	baseline := captureNativeChangeBaseline(ctx, text(task, "cwd"))
	task["coordination"] = coordinationDispatchAdvisory(ctx, currentOrigin(ctx), baseline)
	task["turnId"], task["runtimeSource"], task["agentapiBinary"] = turn, antigravityDesktopProtocol, binary
	task["output"], task["outputTruncated"], task["error"] = "", false, nil
	delete(task, "_turnLifecycle")
	task["processState"], task["status"] = "running", "running"
	observeAgentOwner(task, "running")
	task["metadata"] = nativeAntigravityFacts(ctx, task, "agentapi")
	dispatch := object{"model": field(task["configured"], "model"), "options": options, "reason": args["reason"], "submittedAt": now()}
	if r.name == "agent_send" {
		dispatch["trigger"] = dispatchSendTrigger(args)
	}
	if pack := dispatchPackRecord(args); pack != nil {
		dispatch["pack"] = pack
	}
	task["dispatch"] = dispatch
	if err := recordAgentDispatch(ctx, task, args, r.name); err != nil {
		return nil, err
	}
	if err := recordNativeChangeBaseline(taskID, turn, baseline); err != nil {
		recordLog("WARN", err.Error(), nil)
	}
	if err := saveNativeAgentTask(task); err != nil {
		return nil, err
	}

	priorUsers := 0
	var activeEndpoint antigravityServiceEndpoint
	hasEndpoint := false

	if session != "" {
		priorUsers, _, _, _ = readAntigravityTranscriptTurnState(ctx, session)
		if _, err := antigravitySend(ctx, binary, session, prompt, false); err != nil {
			return nil, err
		}
		activeEndpoint, _, hasEndpoint = findAntigravitySessionEndpoint(ctx, client, session, endpoints)
	} else {
		createBody := object{"prompt": []any{object{"text": prompt}}}
		if projectID := resolveAntigravityProjectID(ctx, text(task, "cwd")); projectID != "" {
			createBody["projectId"] = projectID
		}
		if title := strings.TrimSpace(text(task, "title")); title != "" {
			createBody["title"] = title
		}
		if model := strings.TrimSpace(text(dispatch, "model")); model != "" {
			createBody["model"] = model
		}
		for _, ep := range endpoints {
			res, status, err := antigravityConversationServiceOnce(ctx, client, ep, "CreateConversation", createBody)
			if err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				if status == http.StatusNotFound || status == http.StatusNotImplemented {
					break
				}
				continue
			}
			conv := obj(firstTaskValue(res["conversation"], res))
			createdID := text(conv, "id")
			if uuid.Validate(createdID) == nil {
				session = createdID
				activeEndpoint = ep
				hasEndpoint = true
				break
			}
		}
		if session == "" {
			arguments := []string{"new-conversation"}
			if model := text(dispatch, "model"); model != "" {
				arguments = append(arguments, "--model="+model)
			}
			if title, exists := task["title"].(string); exists {
				arguments = append(arguments, "--title="+title)
			}
			result, err := antigravityCall(ctx, binary, append(arguments, prompt)...)
			if err != nil {
				return nil, err
			}
			session = text(field(result["response"], "newConversation"), "conversationId")
			if session == "" {
				return nil, errors.New("ANTIGRAVITY_CONVERSATION_ID_MISSING")
			}
			if _, err := uuid.Parse(session); err != nil {
				return nil, errors.New("INVALID_ANTIGRAVITY_SESSION")
			}
			activeEndpoint, _, hasEndpoint = findAntigravitySessionEndpoint(ctx, client, session, endpoints)
		}
	}

	task["sessionId"], task["updatedAt"] = session, now()
	metadata := obj(task["metadata"])
	metadata["submission"], metadata["completionObserved"] = "accepted", false
	if err := recordAgentDispatchSubmission(task); err != nil {
		return nil, err
	}
	if err := saveNativeAgentTask(task); err != nil {
		return nil, err
	}
	recordNotificationBindingFailure(row, bindNotification(ctx, args, taskID, turn, text(task, "cwd"),
		object{"op": r.name, "at": row["createdAt"], "requestId": row["requestId"]}))

	if !hasEndpoint {
		if err := recordAgentDispatchObservation(ctx, task, "accepted"); err != nil {
			return nil, err
		}
		return object{"taskId": taskID, "turnId": turn, "sessionId": session, "status": task["status"], "dispatch": dispatch,
			"promptSubmitted": true, "submitted": true, "completionObserved": false}, nil
	}

	startedAt := time.Now()
	idleConfirmations := 0
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("SUBMISSION_UNCONFIRMED: %w", ctx.Err())
		case <-ticker.C:
		}
		pollCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		res, _, pollErr := antigravityConversationServiceOnce(pollCtx, client, activeEndpoint, "GetConversation", object{"conversationId": session})
		cancel()
		if pollErr != nil {
			if nextEp, nextRes, ok := findAntigravitySessionEndpoint(ctx, client, session, endpoints); ok {
				activeEndpoint = nextEp
				res = nextRes
				pollErr = nil
			}
		}
		runState := ""
		if pollErr == nil {
			conv := obj(firstTaskValue(res["conversation"], res))
			runState = text(field(conv, "state"), "runState")
		}
		users, lastReply, hasError, errorMsg := readAntigravityTranscriptTurnState(ctx, session)
		if users > priorUsers && runState == "RUN_STATE_IDLE" {
			if lastReply != "" {
				appendAgentOutputOn(task, lastReply, true)
				applyAgentTurn(task, recordedTurnEvidence(agentTurnKey(task), "completed", 0))
				task["error"], task["stopReason"] = nil, "stop"
				break
			}
			if hasError {
				applyAgentTurn(task, recordedTurnEvidence(agentTurnKey(task), "failed", 0))
				task["error"], task["stopReason"] = errorMsg, "error"
				break
			}
			idleConfirmations++
			if idleConfirmations >= 6 && time.Since(startedAt) > 3*time.Second {
				_, lastReply, _, _ = readAntigravityTranscriptTurnState(ctx, session)
				appendAgentOutputOn(task, lastReply, true)
				applyAgentTurn(task, recordedTurnEvidence(agentTurnKey(task), "completed", 0))
				task["error"], task["stopReason"] = nil, "stop"
				break
			}
		} else {
			idleConfirmations = 0
		}
	}

	task["processState"], task["updatedAt"] = "idle", now()
	metadata["completionObserved"] = true
	recordAntigravityDesktopTurnCheckpoint(task, turn)
	if err := saveNativeAgentTask(task); err != nil {
		return nil, fmt.Errorf("SUBMISSION_UNCONFIRMED: %w", err)
	}
	captureTerminalNativeChanges(ctx, taskID, turn)
	if err := recordAgentDispatchObservation(ctx, task, "accepted"); err != nil {
		recordLog("WARN", "Agent dispatch: "+err.Error(), nil)
	}
	observation := agentTurnObservation(task)
	if err := handleNotificationObservation(ctx, r.service, taskID, turn, observation); err != nil {
		recordLog("WARN", "Agent notification: "+err.Error(), nil)
	}
	wakeNotificationThread(taskID)
	receipt := object{"taskId": taskID, "turnId": turn, "sessionId": session, "status": task["status"], "dispatch": dispatch,
		"promptSubmitted": true, "submitted": true, "completionObserved": true}
	if task["error"] != nil {
		receipt["error"] = task["error"]
	}
	return receipt, nil
}

func notificationAntigravitySend(ctx context.Context, target, body string) error {
	binary := antigravityAgentAPIBinary()
	if binary == "" {
		return errors.New("ANTIGRAVITY_AGENTAPI_NOT_FOUND")
	}
	_, err := antigravitySend(ctx, binary, strings.TrimPrefix(target, "antigravity_"), body, true)
	return err
}
