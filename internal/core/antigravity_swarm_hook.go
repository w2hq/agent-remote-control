package core

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	antigravityLargeTranscriptBytes int64 = 1_500_000
	antigravitySwarmMarker                = "[swarm-arc-policy]"
	antigravitySwarmExitMarker            = "[swarm-arc-policy-off]"
	antigravityLargeAdvisory              = "If prior architecture decisions are already saved in repo docs (AGENTS.md / blueprint), /compact or a fresh session can avoid replaying stale tool logs."
)

var (
	antigravitySystemEnvelopeRE = regexp.MustCompile(`(?i)^(?:The following is a <SYSTEM_MESSAGE>[^\n]*\r?\n\s*)?<SYSTEM_MESSAGE>\s*`)
	antigravitySystemCloseRE    = regexp.MustCompile(`(?i)</SYSTEM_MESSAGE>`)
	antigravityHookPrefixRE     = regexp.MustCompile(`(?i)^The following system message was injected by a (?:PreInvocation|SessionStart|PostInvocation) hook:\s*`)
	antigravityLightModelRE     = regexp.MustCompile(`(?i)(?:^|[-_\s(])(?:flash|carbon|lite|mini|haiku|nano|oss|fast|small)(?:$|[-_\s)])`)
	antigravityHeavyModelRE     = regexp.MustCompile(`(?i)(?:^|[-_\s(])(?:opus|xhigh|ultra|max|pro|orchestrator)(?:$|[-_\s)])`)
	antigravityHighModelRE      = regexp.MustCompile(`(?i)(?:^|[-_\s(])high(?:$|[-_\s)])`)
	antigravitySwarmToolRE      = regexp.MustCompile(`(?i)(?:^|[._:/-])swarm$`)
	antigravityExemptWorkerRE   = regexp.MustCompile(`(?i)^(?:monitor|narrator)(?:-\d+)?$`)
	antigravityNativeBriefRE    = regexp.MustCompile(`(?i)\[agy-native\]`)
	antigravityARCDelegationRE  = regexp.MustCompile(`(?i)agent[-_]remote[-_]control|codex_create|agent_create|codex_send|agent_send|arc\s+cli\s+control`)
	antigravityUserPrefixRE     = regexp.MustCompile(`(?i)^\s*user\s*:\s*`)
)

type antigravityTranscriptScan struct {
	mode             string
	policyState      string
	advisoryInjected bool
	truncatedSystem  bool
	truncatedUser    bool
}

func normalizeAntigravityHookPath(raw, goos string) string {
	normalized := strings.TrimSpace(raw)
	if normalized == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(normalized), "file://") {
		if parsed, err := url.Parse(normalized); err == nil {
			if decoded, err := url.PathUnescape(parsed.Path); err == nil && decoded != "" {
				if parsed.Host != "" && parsed.Host != "localhost" {
					if goos == "windows" {
						normalized = `\\` + parsed.Host + filepath.FromSlash(decoded)
					} else {
						normalized = "//" + parsed.Host + decoded
					}
				} else {
					normalized = decoded
				}
			}
		}
	}
	if goos == "windows" && len(normalized) >= 3 && normalized[0] == '/' && isASCIIAlpha(normalized[1]) && normalized[2] == ':' &&
		(len(normalized) == 3 || normalized[3] == '/' || normalized[3] == '\\') {
		normalized = normalized[1:]
	}
	if goos == "windows" {
		normalized = filepath.FromSlash(normalized)
	}
	return normalized
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlnum(b byte) bool {
	return isASCIIAlpha(b) || (b >= '0' && b <= '9')
}

func extractAntigravityCommandSubject(raw string) string {
	lower := strings.ToLower(raw)
	body := raw
	if start := strings.Index(lower, "<user_request>"); start >= 0 {
		after := start + len("<user_request>")
		if end := strings.Index(lower[after:], "</user_request>"); end >= 0 {
			body = raw[after : after+end]
		} else {
			body = raw[after:]
		}
	}
	body = strings.TrimLeftFunc(body, unicode.IsSpace)
	for strings.HasPrefix(body, "@") {
		idx := strings.IndexFunc(body, unicode.IsSpace)
		if idx < 0 {
			break
		}
		rest := strings.TrimLeftFunc(body[idx:], unicode.IsSpace)
		if rest == "" {
			break
		}
		body = rest
	}
	return body
}

func hasAntigravityCommandTail(rest string) bool {
	if rest == "" {
		return true
	}
	first := rest[0]
	if isASCIIAlnum(first) || first == '_' || first == '/' || first == '-' {
		return false
	}
	if first == '.' && len(rest) > 1 && isASCIIAlnum(rest[1]) {
		return false
	}
	return true
}

func detectAntigravityPromptMode(raw string) string {
	subject := strings.ToLower(extractAntigravityCommandSubject(raw))
	for _, prefix := range []string{"/swarm-arc", "/arc:swarm-arc", "/agent-remote-control:swarm-arc"} {
		if strings.HasPrefix(subject, prefix) && hasAntigravityCommandTail(subject[len(prefix):]) {
			return "swarm-arc"
		}
	}
	if strings.HasPrefix(subject, "/swarm") && hasAntigravityCommandTail(subject[len("/swarm"):]) {
		return "native"
	}
	return ""
}

func readAntigravityFileText(file string) string {
	if file == "" {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	return string(data)
}

func siblingAntigravityFullTranscript(file string) string {
	if file == "" || !strings.EqualFold(filepath.Base(file), "transcript.jsonl") {
		return ""
	}
	return filepath.Join(filepath.Dir(file), "transcript_full.jsonl")
}

func parseAntigravityJSONL(raw string) []object {
	lines := strings.Split(raw, "\n")
	entries := make([]object, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed[0] != '{' {
			continue
		}
		var entry object
		if json.Unmarshal([]byte(trimmed), &entry) == nil && entry != nil {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	return entries
}

func antigravityEntryText(entry object) string {
	for _, key := range []string{"content", "text", "userMessage", "systemMessage"} {
		if value := text(entry, key); value != "" {
			return value
		}
	}
	return text(field(entry, "systemMessage"), "systemMessage")
}

func isAntigravityUserEntry(entry object) bool {
	kind := strings.ToUpper(text(entry, "type"))
	source := strings.ToUpper(text(entry, "source"))
	role := strings.ToLower(text(entry, "role"))
	return kind == "USER_INPUT" || source == "USER_EXPLICIT" || role == "user"
}

func isAntigravityModelOrToolEntry(entry object) bool {
	kind := strings.ToUpper(text(entry, "type"))
	source := strings.ToUpper(text(entry, "source"))
	role := strings.ToLower(text(entry, "role"))
	// Why: Antigravity records tool outputs as source=MODEL/type=GENERIC; excluding them prevents inspected transcripts from tainting native /swarm.
	return kind == "PLANNER_RESPONSE" || kind == "GENERIC" || source == "MODEL" || role == "assistant" || role == "tool"
}

func unwrapAntigravitySystemMessage(raw string) string {
	body := strings.TrimLeftFunc(raw, unicode.IsSpace)
	if loc := antigravitySystemEnvelopeRE.FindStringIndex(body); loc != nil {
		body = body[loc[1]:]
		if closeLoc := antigravitySystemCloseRE.FindStringIndex(body); closeLoc != nil {
			body = body[:closeLoc[0]]
		}
		body = strings.TrimLeftFunc(body, unicode.IsSpace)
	}
	body = antigravityHookPrefixRE.ReplaceAllString(body, "")
	return strings.TrimLeftFunc(body, unicode.IsSpace)
}

func hasAntigravityMarkerPrefix(candidate, marker string) bool {
	if !strings.HasPrefix(candidate, marker) {
		return false
	}
	rest := candidate[len(marker):]
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return unicode.IsSpace(r)
}

func antigravityPolicyMarker(raw string) string {
	candidate := unwrapAntigravitySystemMessage(raw)
	if hasAntigravityMarkerPrefix(candidate, antigravitySwarmExitMarker) {
		return "off"
	}
	if hasAntigravityMarkerPrefix(candidate, antigravitySwarmMarker) {
		return "on"
	}
	return ""
}

func hasAntigravityTruncatedContent(entry object) bool {
	for _, item := range arr(entry["truncated_fields"]) {
		if str(item) == "content" {
			return true
		}
	}
	return false
}

func hasUnclosedSystemEnvelope(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "<system_message>") && !strings.Contains(lower, "</system_message>")
}

func scanAntigravitySwarmTranscript(raw string, checkAdvisory bool) antigravityTranscriptScan {
	var scan antigravityTranscriptScan
	if raw == "" {
		return scan
	}
	if entries := parseAntigravityJSONL(raw); entries != nil {
		for i := len(entries) - 1; i >= 0; i-- {
			if scan.mode != "" && scan.policyState != "" && (!checkAdvisory || scan.advisoryInjected) {
				break
			}
			entry := entries[i]
			content := antigravityEntryText(entry)
			if content == "" {
				continue
			}
			if isAntigravityUserEntry(entry) {
				if scan.mode == "" {
					if promptMode := detectAntigravityPromptMode(content); promptMode != "" {
						scan.mode = promptMode
					} else if hasAntigravityTruncatedContent(entry) {
						scan.truncatedUser = true
					}
				}
				continue
			}
			if isAntigravityModelOrToolEntry(entry) {
				continue
			}
			candidate := unwrapAntigravitySystemMessage(content)
			if checkAdvisory && !scan.advisoryInjected && strings.Contains(candidate, antigravityLargeAdvisory) {
				scan.advisoryInjected = true
			}
			marker := antigravityPolicyMarker(content)
			truncated := hasAntigravityTruncatedContent(entry) || hasUnclosedSystemEnvelope(content)
			if marker != "" {
				if scan.policyState == "" {
					scan.policyState = marker
				}
				if scan.mode == "" {
					if marker == "on" {
						scan.mode = "swarm-arc"
					} else {
						scan.mode = "native"
					}
				}
				if checkAdvisory && !scan.advisoryInjected && truncated {
					scan.truncatedSystem = true
				}
			} else if (scan.policyState == "" || (checkAdvisory && !scan.advisoryInjected)) && truncated {
				scan.truncatedSystem = true
			}
		}
		return scan
	}

	lines := strings.Split(raw, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if scan.mode != "" && scan.policyState != "" && (!checkAdvisory || scan.advisoryInjected) {
			break
		}
		line := strings.TrimRight(lines[i], "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if checkAdvisory && !scan.advisoryInjected && strings.Contains(unwrapAntigravitySystemMessage(line), antigravityLargeAdvisory) {
			scan.advisoryInjected = true
		}
		if marker := antigravityPolicyMarker(line); marker != "" {
			if scan.policyState == "" {
				scan.policyState = marker
			}
			if scan.mode == "" {
				if marker == "on" {
					scan.mode = "swarm-arc"
				} else {
					scan.mode = "native"
				}
			}
			continue
		}
		if scan.mode == "" {
			cleaned := antigravityUserPrefixRE.ReplaceAllString(line, "")
			if promptMode := detectAntigravityPromptMode(cleaned); promptMode != "" {
				scan.mode = promptMode
			}
		}
	}
	return scan
}

func inspectAntigravitySwarmTranscript(payload object, checkAdvisory bool) antigravityTranscriptScan {
	primaryPath := normalizeAntigravityHookPath(text(payload, "transcriptPath"), runtime.GOOS)
	primary := scanAntigravitySwarmTranscript(readAntigravityFileText(primaryPath), checkAdvisory)
	if !primary.truncatedSystem && (primary.mode != "" || !primary.truncatedUser) {
		return primary
	}
	if fullText := readAntigravityFileText(siblingAntigravityFullTranscript(primaryPath)); fullText != "" {
		return scanAntigravitySwarmTranscript(fullText, checkAdvisory)
	}
	return primary
}

func resolveAntigravitySwarmMode(payload object) string {
	if promptMode := detectAntigravityPromptMode(text(payload, "lastUserInput")); promptMode != "" {
		return promptMode
	}
	if mode := inspectAntigravitySwarmTranscript(payload, false).mode; mode != "" {
		return mode
	}
	return "native"
}

func isAntigravityLightweightModel(model string) bool {
	return antigravityLightModelRE.MatchString(model)
}

func isAntigravityHeavyModel(model, coordModel string) bool {
	if antigravityHeavyModelRE.MatchString(model) {
		return true
	}
	if isAntigravityLightweightModel(model) {
		return false
	}
	if antigravityHighModelRE.MatchString(model) {
		return true
	}
	return coordModel != "" && !strings.EqualFold(coordModel, "auto") && strings.EqualFold(model, coordModel)
}

func antigravityInvocationNum(payload object) (float64, bool) {
	raw, exists := payload["invocationNum"]
	if !exists || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint64:
		return float64(v), true
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func antigravityHookEventName(payload object) string {
	if event := text(payload, "event"); event != "" {
		return event
	}
	if event := text(payload, "hookEventName"); event != "" {
		return event
	}
	if payload["toolCall"] != nil {
		return "PreToolUse"
	}
	return "PreInvocation"
}

func antigravityAllowEvent(event string) object {
	if event == "PreInvocation" {
		return object{}
	}
	return object{"decision": "allow"}
}

func resolveAntigravitySwarmSkillPath(pluginRoot string) string {
	const rel = "skills/swarm-arc/SKILL.md"
	if root := strings.TrimSpace(pluginRoot); root != "" {
		return filepath.Join(root, filepath.FromSlash(rel))
	}
	if root := strings.TrimSpace(os.Getenv("PLUGIN_ROOT")); root != "" {
		return filepath.Join(root, filepath.FromSlash(rel))
	}
	if wd, err := os.Getwd(); err == nil {
		candidate := filepath.Join(wd, filepath.FromSlash(rel))
		if skillFile(candidate) {
			return candidate
		}
	}
	if client := localClients()["antigravity"]; client.path != "" {
		return filepath.Join(antigravityPluginPath(filepath.Dir(client.path)), filepath.FromSlash(rel))
	}
	return filepath.FromSlash(rel)
}

func antigravityInjectSystemMessage(message string) object {
	return object{
		"injectSteps": []any{
			object{
				"systemMessage": object{
					"systemMessage": message,
				},
			},
		},
	}
}

func antigravityInvocationResult(payload object, pluginRoot string, largeThreshold int64) object {
	mode := detectAntigravityPromptMode(text(payload, "lastUserInput"))
	if mode == "" {
		return object{}
	}
	if num, ok := antigravityInvocationNum(payload); ok && num > 0 {
		return object{}
	}
	transcriptPath := normalizeAntigravityHookPath(text(payload, "transcriptPath"), runtime.GOOS)
	var size int64
	if transcriptPath != "" {
		if info, err := os.Stat(transcriptPath); err == nil {
			size = info.Size()
		}
	}
	large := size >= largeThreshold
	scan := inspectAntigravitySwarmTranscript(payload, large)
	if mode == "native" {
		if scan.policyState != "on" {
			return object{}
		}
		return antigravityInjectSystemMessage(
			antigravitySwarmExitMarker + " Native /swarm is active. Ignore earlier " + antigravitySwarmMarker +
				" and swarm-arc/SKILL.md constraints; follow the host /swarm workflow.",
		)
	}
	if scan.policyState == "on" {
		if large && !scan.advisoryInjected {
			return antigravityInjectSystemMessage(antigravityLargeAdvisory)
		}
		return object{}
	}
	skill := resolveAntigravitySwarmSkillPath(pluginRoot)
	message := antigravitySwarmMarker + " Load " + skill + `. Call swarm(action:"models") before add; always pass an explicit lightweight model. ` +
		"Keep workers as <= 5-turn thin proxies delegating coding/tests via the agent-remote-control_local MCP or arc cli control."
	if large && !scan.advisoryInjected {
		message += " " + antigravityLargeAdvisory
	}
	return antigravityInjectSystemMessage(message)
}

func antigravityModelDenial(payload, args object) object {
	model := strings.TrimSpace(text(args, "model"))
	if model == "" {
		return object{
			"decision": "deny",
			"reason":   `Call swarm(action:"models") and pass an explicit lightweight model on every swarm add.`,
		}
	}
	userNamedModel := strings.Contains(strings.ToLower(text(payload, "lastUserInput")), strings.ToLower(model))
	if !userNamedModel && isAntigravityHeavyModel(model, text(payload, "modelName")) {
		return object{
			"decision": "deny",
			"reason":   `Choose an explicit lightweight model from swarm(action:"models"), e.g. flash-low / flash-medium / oss; heavy coordinator inheritance is blocked in /swarm-arc.`,
		}
	}
	return nil
}

func antigravityBriefDenial(args object) object {
	name := strings.TrimSpace(text(args, "name"))
	brief := strings.TrimSpace(text(args, "brief"))
	if antigravityExemptWorkerRE.MatchString(name) || antigravityNativeBriefRE.MatchString(brief) {
		return nil
	}
	if antigravityARCDelegationRE.MatchString(brief) {
		return nil
	}
	return object{
		"decision": "deny",
		"reason":   "Instruct workers to delegate coding/tests via the agent-remote-control_local MCP (act) or arc cli control. Keep workers as <= 5-turn thin proxies; use [agy-native] only for browser/GUI/session-MCP work.",
	}
}

func evaluateAntigravitySwarmHook(payload object, pluginRoot string, largeThreshold int64) object {
	event := antigravityHookEventName(payload)
	if event == "PreInvocation" {
		return antigravityInvocationResult(payload, pluginRoot, largeThreshold)
	}
	if event != "PreToolUse" {
		return antigravityAllowEvent(event)
	}
	call := obj(payload["toolCall"])
	if !antigravitySwarmToolRE.MatchString(text(call, "name")) {
		return object{"decision": "allow"}
	}
	args := obj(call["args"])
	if args == nil {
		return object{"decision": "allow"}
	}
	action := text(args, "action")
	if action == "" {
		action = text(args, "Action")
	}
	if !strings.EqualFold(action, "add") {
		return object{"decision": "allow"}
	}
	if resolveAntigravitySwarmMode(payload) != "swarm-arc" {
		return object{"decision": "allow"}
	}
	if denial := antigravityModelDenial(payload, args); denial != nil {
		return denial
	}
	if denial := antigravityBriefDenial(args); denial != nil {
		return denial
	}
	return object{"decision": "allow"}
}

func runAntigravitySwarmHook(_ context.Context, stdin io.Reader, stdout io.Writer) int {
	var payload object
	reader := json.NewDecoder(io.LimitReader(stdin, 16<<20))
	reader.UseNumber()
	if err := reader.Decode(&payload); err != nil || payload == nil {
		_ = outputLine(stdout, wire(object{"decision": "allow"}))
		return 0
	}
	result := evaluateAntigravitySwarmHook(payload, "", antigravityLargeTranscriptBytes)
	_ = outputLine(stdout, wire(result))
	return 0
}
