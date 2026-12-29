package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/whzxc/agent-remote-control/internal/platform"
)

const antigravityDesktopProtocol = "antigravity-agentapi"

type antigravityDaemonAffinity struct {
	PID          int    `json:"pid,omitempty"`
	ProcessStart string `json:"processStart,omitempty"`
	Port         uint16 `json:"port,omitempty"`
	Kind         string `json:"kind,omitempty"`
}

func parseAntigravityDaemonAffinity(value any) *antigravityDaemonAffinity {
	switch v := value.(type) {
	case nil:
		return nil
	case *antigravityDaemonAffinity:
		if v == nil {
			return nil
		}
		return normalizeAntigravityDaemonAffinity(*v)
	case antigravityDaemonAffinity:
		return normalizeAntigravityDaemonAffinity(v)
	}
	row := obj(value)
	if row == nil {
		return nil
	}
	pid := uintOr(row["pid"], 0)
	if pid > 1<<31-1 {
		pid = 0
	}
	port := uintOr(row["port"], 0)
	if port == 0 {
		if p, ok := row["port"].(uint16); ok {
			port = uint64(p)
		}
	}
	if port > 65535 {
		port = 0
	}
	return normalizeAntigravityDaemonAffinity(antigravityDaemonAffinity{
		PID:          int(pid),
		ProcessStart: text(row, "processStart"),
		Port:         uint16(port),
		Kind:         text(row, "kind"),
	})
}

func normalizeAntigravityDaemonAffinity(raw antigravityDaemonAffinity) *antigravityDaemonAffinity {
	start := strings.TrimSpace(raw.ProcessStart)
	if len(start) > 128 || strings.ContainsFunc(start, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsControl(r) || unicode.IsSpace(r) }) {
		start = ""
	}
	pid := raw.PID
	if pid <= 0 || pid > 1<<31-1 || start == "" {
		return nil
	}
	kind := strings.TrimSpace(raw.Kind)
	if kind != "desktop" && kind != "cli" {
		kind = ""
	}
	return &antigravityDaemonAffinity{PID: pid, ProcessStart: start, Port: raw.Port, Kind: kind}
}

func (a *antigravityDaemonAffinity) object() object {
	normalized := parseAntigravityDaemonAffinity(a)
	if normalized == nil {
		return nil
	}
	out := object{}
	if normalized.PID > 0 && normalized.ProcessStart != "" {
		out["pid"], out["processStart"] = normalized.PID, normalized.ProcessStart
	}
	if normalized.Port > 0 {
		out["port"] = int(normalized.Port)
	}
	if normalized.Kind != "" {
		out["kind"] = normalized.Kind
	}
	return out
}

func (a *antigravityDaemonAffinity) key() string {
	data := a.object()
	if data == nil {
		return ""
	}
	return wire(data)
}

func sameAntigravityDaemonAffinity(a, b *antigravityDaemonAffinity) bool {
	na, nb := parseAntigravityDaemonAffinity(a), parseAntigravityDaemonAffinity(b)
	if na == nil || nb == nil {
		return na == nil && nb == nil
	}
	return *na == *nb
}

func antigravityDaemonHintsCompatible(a, b *antigravityDaemonAffinity) bool {
	na, nb := parseAntigravityDaemonAffinity(a), parseAntigravityDaemonAffinity(b)
	if na == nil || nb == nil {
		return true
	}
	return na.PID == nb.PID && na.ProcessStart == nb.ProcessStart
}

func parseAntigravityLSPort(raw string) uint16 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	hostPort := trimmed
	if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return 0
		}
		hostPort = parsed.Host
	}
	host, portText, err := net.SplitHostPort(hostPort)
	if err != nil {
		return 0
	}
	lowerHost := strings.ToLower(strings.TrimSpace(host))
	if lowerHost != "" && lowerHost != "localhost" && lowerHost != "127.0.0.1" && lowerHost != "::1" {
		return 0
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return 0
	}
	return uint16(port)
}

func antigravityRecordAffinity(record antigravityDaemonRecord) *antigravityDaemonAffinity {
	port := record.httpPort
	if port == 0 {
		port = record.httpsPort
	}
	return normalizeAntigravityDaemonAffinity(antigravityDaemonAffinity{
		PID:          record.pid,
		ProcessStart: record.processStart,
		Port:         port,
		Kind:         record.kind,
	})
}

func antigravityRecordEnv(record antigravityDaemonRecord) map[string]string {
	if record.httpPort == 0 {
		return nil
	}
	return map[string]string{
		"ANTIGRAVITY_LS_ADDRESS": fmt.Sprintf("127.0.0.1:%d", record.httpPort),
		"ANTIGRAVITY_CSRF_TOKEN": record.csrf,
	}
}

func resolveAntigravityDaemonFromRecords(records []antigravityDaemonRecord, getenv func(string) string, ancestors []int) *antigravityDaemonAffinity {
	rawAddress := ""
	port := uint16(0)
	csrf := ""
	if getenv != nil {
		rawAddress = strings.TrimSpace(getenv("ANTIGRAVITY_LS_ADDRESS"))
		port = parseAntigravityLSPort(rawAddress)
		csrf = strings.TrimSpace(getenv("ANTIGRAVITY_CSRF_TOKEN"))
	}
	if rawAddress != "" && port == 0 {
		return nil
	}
	matchesPort := func(r antigravityDaemonRecord) bool {
		return port != 0 && (r.httpPort == port || r.httpsPort == port)
	}
	// Enforce all supplied environment constraints before considering ancestor fallbacks so invalid or contradictory hints never silently bind an unrelated ancestor.
	if port != 0 || csrf != "" {
		matchesEnv := func(r antigravityDaemonRecord) bool {
			if port != 0 && !matchesPort(r) {
				return false
			}
			if csrf != "" && r.csrf != csrf {
				return false
			}
			return true
		}
		for _, ancestor := range ancestors {
			if ancestor <= 0 {
				continue
			}
			for _, r := range records {
				if r.pid == ancestor && matchesEnv(r) {
					return antigravityRecordAffinity(r)
				}
			}
		}
		for _, r := range records {
			if matchesEnv(r) {
				return antigravityRecordAffinity(r)
			}
		}
		return nil
	}
	for _, ancestor := range ancestors {
		if ancestor <= 0 {
			continue
		}
		for _, r := range records {
			if r.pid == ancestor {
				return antigravityRecordAffinity(r)
			}
		}
	}
	return nil
}

func resolveCurrentAntigravityDaemon(getenv func(string) string, pid int) (*antigravityDaemonAffinity, bool) {
	var ancestors []int
	if pid > 0 {
		ancestors = platform.ProcessAncestors(pid, 8)
	}
	rawAddress := ""
	port := uint16(0)
	csrf := ""
	if getenv != nil {
		rawAddress = strings.TrimSpace(getenv("ANTIGRAVITY_LS_ADDRESS"))
		port = parseAntigravityLSPort(rawAddress)
		csrf = strings.TrimSpace(getenv("ANTIGRAVITY_CSRF_TOKEN"))
	}
	if rawAddress != "" && port == 0 {
		return nil, true
	}
	readRecords := func() []antigravityDaemonRecord {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return antigravityDaemonRecords(home)
		}
		return nil
	}
	hasContradictoryPort := func(records []antigravityDaemonRecord) bool {
		if port == 0 || csrf == "" {
			return false
		}
		return slices.ContainsFunc(records, func(r antigravityDaemonRecord) bool {
			return (r.httpPort == port || r.httpsPort == port) && r.csrf != csrf
		})
	}
	records := readRecords()
	if affinity := resolveAntigravityDaemonFromRecords(records, getenv, ancestors); affinity != nil {
		return affinity, false
	}
	// Why: retry briefly on startup races where ANTIGRAVITY_LS_ADDRESS or ANTIGRAVITY_CSRF_TOKEN is exported right before hub_*.json appears.
	if (port != 0 || csrf != "") && !hasContradictoryPort(records) {
		for range 2 {
			time.Sleep(50 * time.Millisecond)
			records = readRecords()
			if affinity := resolveAntigravityDaemonFromRecords(records, getenv, ancestors); affinity != nil {
				return affinity, false
			}
			if hasContradictoryPort(records) {
				break
			}
		}
	}
	// Fail closed whenever Antigravity daemon env vars were supplied but could not be verified against a live daemon.
	return nil, rawAddress != "" || csrf != ""
}

func antigravityDaemonSnapshotKey(records []antigravityDaemonRecord) string {
	rows := make([]any, 0, len(records))
	for _, r := range records {
		if r.httpPort == 0 {
			continue
		}
		rows = append(rows, []any{r.pid, r.processStart, r.httpPort, r.kind})
	}
	return wire(rows)
}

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

type antigravityDaemonCandidate struct {
	env      map[string]string
	affinity *antigravityDaemonAffinity
}

func antigravityProcessAlive(pid int, processStart string) bool {
	return pid > 0 && processStart != "" && platform.ProcessStart(pid) == processStart
}

func antigravityLiveDaemonRecords() []antigravityDaemonRecord {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return antigravityDaemonRecords(home)
}

func antigravityLiveDaemonCandidatesFromRecords(records []antigravityDaemonRecord) []antigravityDaemonCandidate {
	seen := map[string]bool{}
	var candidates []antigravityDaemonCandidate
	for _, record := range records {
		env := antigravityRecordEnv(record)
		if env == nil {
			continue
		}
		key := env["ANTIGRAVITY_LS_ADDRESS"] + "\x00" + env["ANTIGRAVITY_CSRF_TOKEN"]
		if seen[key] {
			continue
		}
		seen[key] = true
		candidates = append(candidates, antigravityDaemonCandidate{
			env:      env,
			affinity: antigravityRecordAffinity(record),
		})
	}
	return candidates
}

func antigravityLiveDaemonEnvs() []map[string]string {
	candidates := antigravityLiveDaemonCandidatesFromRecords(antigravityLiveDaemonRecords())
	envs := make([]map[string]string, 0, len(candidates))
	for _, candidate := range candidates {
		envs = append(envs, candidate.env)
	}
	return envs
}

func redactAntigravitySecret(message string, secrets ...string) string {
	if message == "" {
		return message
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		message = strings.ReplaceAll(message, secret, "[redacted]")
		if canon := wire(secret); len(canon) >= 2 {
			if escaped := canon[1 : len(canon)-1]; escaped != "" && escaped != secret {
				message = strings.ReplaceAll(message, escaped, "[redacted]")
			}
		}
		if encoded, err := json.Marshal(secret); err == nil && len(encoded) >= 2 {
			if escaped := string(encoded[1 : len(encoded)-1]); escaped != "" && escaped != secret {
				message = strings.ReplaceAll(message, escaped, "[redacted]")
			}
		}
	}
	return message
}

func redactAntigravityValue(value any, secrets ...string) any {
	switch v := value.(type) {
	case string:
		return redactAntigravitySecret(v, secrets...)
	case object:
		out := make(object, len(v))
		for k, item := range v {
			out[redactAntigravitySecret(k, secrets...)] = redactAntigravityValue(item, secrets...)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactAntigravityValue(item, secrets...)
		}
		return out
	default:
		return value
	}
}

func redactAntigravityStream(raw []byte, secrets ...string) string {
	var parsed object
	if len(raw) > 0 && decodeObject(raw, &parsed) == nil && parsed != nil {
		parsed = obj(redactAntigravityValue(parsed, secrets...))
		if msg := strings.TrimSpace(text(parsed, "error")); msg != "" {
			return redactAntigravitySecret(msg, secrets...)
		}
		if msg := strings.TrimSpace(text(parsed["response"], "error")); msg != "" {
			return redactAntigravitySecret(msg, secrets...)
		}
		return redactAntigravitySecret(wire(parsed), secrets...)
	}
	return redactAntigravitySecret(strings.TrimSpace(decodeCommandOutput(raw)), secrets...)
}

func antigravityErrorDetail(output, stderr []byte, secrets ...string) string {
	var parsed object
	if len(output) > 0 && decodeObject(output, &parsed) == nil && parsed != nil {
		parsed = obj(redactAntigravityValue(parsed, secrets...))
		if msg := strings.TrimSpace(text(parsed, "error")); msg != "" {
			return redactAntigravitySecret(msg, secrets...)
		}
		if msg := strings.TrimSpace(text(parsed["response"], "error")); msg != "" {
			return redactAntigravitySecret(msg, secrets...)
		}
		if parsed["error"] != nil || field(parsed["response"], "error") != nil {
			return redactAntigravitySecret(wire(parsed), secrets...)
		}
		if msg := redactAntigravityStream(stderr, secrets...); msg != "" {
			return msg
		}
		return redactAntigravitySecret(wire(parsed), secrets...)
	}
	if msg := redactAntigravityStream(stderr, secrets...); msg != "" {
		return msg
	}
	return redactAntigravityStream(output, secrets...)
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
	secrets := []string{extra["ANTIGRAVITY_CSRF_TOKEN"], os.Getenv("ANTIGRAVITY_CSRF_TOKEN")}
	redact := func(message string) string {
		return redactAntigravitySecret(message, secrets...)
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
			if detail := antigravityErrorDetail(output, exit.Stderr, secrets...); detail != "" {
				return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_FAILED: %s", detail)
			}
		}
		return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_FAILED: %s", redact(err.Error()))
	}
	var response object
	if err := decodeObject(output, &response); err != nil {
		if detail := antigravityErrorDetail(output, nil, secrets...); detail != "" {
			return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_INVALID_RESPONSE: %w: %s", err, detail)
		}
		return nil, fmt.Errorf("ANTIGRAVITY_AGENTAPI_INVALID_RESPONSE: %w", err)
	}
	if response["error"] != nil || field(response["response"], "error") != nil {
		return nil, errors.New("ANTIGRAVITY_AGENTAPI_FAILED: " + redact(wire(redactAntigravityValue(response, secrets...))))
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

func antigravityDefaultDaemonCandidates(records []antigravityDaemonRecord, envAddress, envToken string) []antigravityDaemonCandidate {
	candidates := antigravityLiveDaemonCandidatesFromRecords(records)
	address := strings.TrimSpace(envAddress)
	if len(candidates) == 0 {
		return append(candidates, antigravityDaemonCandidate{})
	}
	if address != "" {
		envPort := parseAntigravityLSPort(address)
		for _, candidate := range candidates {
			if (candidate.env["ANTIGRAVITY_LS_ADDRESS"] == address || (envPort != 0 && parseAntigravityLSPort(candidate.env["ANTIGRAVITY_LS_ADDRESS"]) == envPort)) &&
				candidate.env["ANTIGRAVITY_CSRF_TOKEN"] == envToken {
				return candidates
			}
		}
		return append(candidates, antigravityDaemonCandidate{})
	}
	return candidates
}

func resolveAntigravitySendCandidates(records []antigravityDaemonRecord, affinity *antigravityDaemonAffinity, processAlive func(int, string) bool, envAddress, envToken, agentAPIOverride string) ([]antigravityDaemonCandidate, error) {
	affinity = parseAntigravityDaemonAffinity(affinity)
	if affinity == nil {
		return antigravityDefaultDaemonCandidates(records, envAddress, envToken), nil
	}
	desktopCandidates := func() []antigravityDaemonCandidate {
		var desktops []antigravityDaemonRecord
		for _, record := range records {
			if record.kind == "desktop" {
				desktops = append(desktops, record)
			}
		}
		return antigravityLiveDaemonCandidatesFromRecords(desktops)
	}
	envMatchesPort := func(port uint16) bool {
		return port != 0 && parseAntigravityLSPort(envAddress) == port
	}
	var matched *antigravityDaemonRecord
	for i := range records {
		r := &records[i]
		if r.pid != affinity.PID || r.processStart != affinity.ProcessStart || r.httpPort == 0 {
			continue
		}
		if affinity.Port != 0 && r.httpPort == affinity.Port {
			matched = r
			break
		}
		if matched == nil {
			matched = r
		}
	}
	if matched != nil {
		return []antigravityDaemonCandidate{{
			env:      antigravityRecordEnv(*matched),
			affinity: antigravityRecordAffinity(*matched),
		}}, nil
	}
	if processAlive != nil && processAlive(affinity.PID, affinity.ProcessStart) {
		if envMatchesPort(affinity.Port) && (strings.TrimSpace(envToken) != "" || agentAPIOverride != "") {
			return []antigravityDaemonCandidate{{affinity: affinity}}, nil
		}
		return nil, errors.New("ANTIGRAVITY_DAEMON_UNAVAILABLE: bound Antigravity daemon is running without an active HTTP endpoint")
	}
	if affinity.Kind == "desktop" {
		if desktops := desktopCandidates(); len(desktops) > 0 {
			return desktops, nil
		}
		return nil, errors.New("ANTIGRAVITY_DAEMON_UNAVAILABLE: bound Antigravity Desktop daemon exited and no Desktop daemon is running")
	}
	return nil, errors.New("ANTIGRAVITY_BOUND_DAEMON_EXITED: bound Antigravity daemon is no longer running")
}

func antigravitySendCandidates(affinity *antigravityDaemonAffinity) ([]antigravityDaemonCandidate, error) {
	return resolveAntigravitySendCandidates(
		antigravityLiveDaemonRecords(),
		affinity,
		antigravityProcessAlive,
		strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS")),
		os.Getenv("ANTIGRAVITY_CSRF_TOKEN"),
		os.Getenv("ARC_ANTIGRAVITY_AGENTAPI"),
	)
}

func antigravityCall(ctx context.Context, binary string, args ...string) (object, *antigravityDaemonAffinity, error) {
	var failures error
	candidates := antigravityDefaultDaemonCandidates(
		antigravityLiveDaemonRecords(),
		strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS")),
		os.Getenv("ANTIGRAVITY_CSRF_TOKEN"),
	)
	for _, candidate := range candidates {
		response, err := antigravityCallOnce(ctx, binary, candidate.env, args...)
		if err == nil {
			return response, candidate.affinity, nil
		}
		if ctx.Err() != nil || !localNotificationTransportFailure(err) {
			return nil, nil, errors.Join(failures, err)
		}
		failures = errors.Join(failures, err)
	}
	return nil, nil, failures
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

func antigravitySend(ctx context.Context, binary, session, body string, notification bool, affinity *antigravityDaemonAffinity) (object, error) {
	if _, err := uuid.Parse(session); err != nil {
		return nil, errors.New("INVALID_ANTIGRAVITY_SESSION")
	}
	candidates, err := antigravitySendCandidates(affinity)
	if err != nil {
		return nil, err
	}
	args := []string{"send-message"}
	if notification {
		args = append(args, "--title=ARC Notification")
	}
	var failures error
	for _, candidate := range candidates {
		if err := antigravityMetadata(ctx, binary, session, candidate.env); err != nil {
			failures = errors.Join(failures, err)
			if ctx.Err() != nil {
				return nil, failures
			}
			continue
		}
		result, err := antigravityCallOnce(ctx, binary, candidate.env, append(args, session, body)...)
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

func submitAntigravityDesktop(ctx context.Context, r operationRequest, row, task object, binary string) (object, error) {
	options := obj(field(task["configured"], "options"))
	if text(options, "effort") != "" || nonemptyTaskText(text(options, "mode"), "accept-edits") != "accept-edits" {
		return nil, errors.New("UNSUPPORTED_DISPATCH_CONFIGURATION: agentapi supports model selection on create; effort and mode require agy")
	}
	taskID, session := text(task, "taskId"), text(task, "sessionId")
	turn := id()
	args := obj(row["arguments"])
	row["turnId"] = turn
	if err := agentReceiptCheckpoint(ctx, row, "submitting"); err != nil {
		return nil, err
	}
	baseline := captureNativeChangeBaseline(ctx, text(task, "cwd"))
	task["coordination"] = coordinationDispatchAdvisory(ctx, currentOrigin(ctx), baseline)
	task["turnId"], task["runtimeSource"], task["agentapiBinary"] = turn, antigravityDesktopProtocol, binary
	task["processState"], task["status"] = "running", "idle"
	task["metadata"] = nativeAntigravityFacts(ctx, task, "agentapi")
	dispatch := object{"model": field(task["configured"], "model"), "options": options, "reason": args["reason"], "submittedAt": now()}
	if r.name == "agent_send" {
		dispatch["trigger"] = dispatchSendTrigger(args)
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
	prompt := text(args, "prompt")
	if session != "" {
		if _, err := antigravitySend(ctx, binary, session, prompt, false, parseAntigravityDaemonAffinity(task["agentapiDaemon"])); err != nil {
			return nil, err
		}
	} else {
		arguments := []string{"new-conversation"}
		if model := text(dispatch, "model"); model != "" {
			arguments = append(arguments, "--model="+model)
		}
		if title, exists := task["title"].(string); exists {
			arguments = append(arguments, "--title="+title)
		}
		result, daemon, err := antigravityCall(ctx, binary, append(arguments, prompt)...)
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
		if daemon != nil {
			task["agentapiDaemon"] = daemon.object()
		}
	}
	task["sessionId"], task["updatedAt"] = session, now()
	metadata := obj(task["metadata"])
	metadata["submission"], metadata["completionObserved"] = "accepted", false
	if err := recordAgentDispatchSubmission(task); err != nil {
		return nil, err
	}
	if err := recordAgentDispatchObservation(ctx, task, "accepted"); err != nil {
		return nil, err
	}
	if err := saveNativeAgentTask(task); err != nil {
		return nil, err
	}
	recordNotificationBindingFailure(row, bindNotification(ctx, args, taskID, turn, text(task, "cwd"),
		object{"op": r.name, "at": row["createdAt"], "requestId": row["requestId"]}))
	return object{"taskId": taskID, "turnId": turn, "sessionId": session, "status": task["status"], "dispatch": dispatch,
		"promptSubmitted": true, "submitted": true, "completionObserved": false}, nil
}

func notificationAntigravitySend(ctx context.Context, target string, affinity *antigravityDaemonAffinity, body string) error {
	binary := antigravityAgentAPIBinary()
	if binary == "" {
		return errors.New("ANTIGRAVITY_AGENTAPI_NOT_FOUND")
	}
	_, err := antigravitySend(ctx, binary, strings.TrimPrefix(target, "antigravity_"), body, true, affinity)
	return err
}

func localAntigravityTransportReadyWith(records []antigravityDaemonRecord, affinity *antigravityDaemonAffinity) bool {
	if antigravityAgentAPIBinary() == "" {
		return false
	}
	affinity = parseAntigravityDaemonAffinity(affinity)
	if affinity == nil {
		return len(antigravityLiveDaemonCandidatesFromRecords(records)) != 0 ||
			strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS")) != "" ||
			os.Getenv("ARC_ANTIGRAVITY_AGENTAPI") != ""
	}
	candidates, err := resolveAntigravitySendCandidates(
		records,
		affinity,
		antigravityProcessAlive,
		strings.TrimSpace(os.Getenv("ANTIGRAVITY_LS_ADDRESS")),
		os.Getenv("ANTIGRAVITY_CSRF_TOKEN"),
		os.Getenv("ARC_ANTIGRAVITY_AGENTAPI"),
	)
	return err == nil && len(candidates) > 0
}

func localAntigravityTransportReadyFor(affinity *antigravityDaemonAffinity) bool {
	return localAntigravityTransportReadyWith(antigravityLiveDaemonRecords(), affinity)
}
