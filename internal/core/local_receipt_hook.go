package core

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const localHookRoute = "cli/local-hook/antigravity"
const localHookTTL = 15 * time.Second

type generatedReceiptIDKey struct{}

type localHookCall struct {
	fingerprint, callID, conversation string
	daemon                            *antigravityDaemonAffinity
	daemonUnresolved                  bool
	expires                           time.Time
}

type localHookCalls struct {
	sync.Mutex
	pending []localHookCall
}

func localHookOperation(envelope any) bool {
	op := text(envelope, "op")
	if op == "device" {
		return localCallerOperation(text(field(envelope, "args"), "op"))
	}
	return localCallerOperation(op)
}

func localHookFingerprint(envelope any, generatedReceiptID string) string {
	if !localHookOperation(envelope) {
		return ""
	}
	op := text(envelope, "op")
	args := obj(field(envelope, "args"))
	if args == nil {
		args = object{}
	}
	request := text(envelope, "requestId")
	if request == "" || request == generatedReceiptID {
		if op == "device" {
			request = text(field(args, "args"), "requestId")
		} else {
			request = text(args, "requestId")
		}
	}
	if op == "device" {
		if inner := obj(args["args"]); request != "" && inner["requestId"] == request {
			args = maps.Clone(args)
			inner = maps.Clone(inner)
			delete(inner, "requestId")
			args["args"] = inner
		}
	} else if request != "" && args["requestId"] == request {
		args = maps.Clone(args)
		delete(args, "requestId")
	}
	return hash([]byte(wire([]any{op, request, args})))
}

func (h *localHookCalls) prune(now time.Time) {
	h.pending = slices.DeleteFunc(h.pending, func(call localHookCall) bool { return !now.Before(call.expires) })
}

func (h *localHookCalls) add(fingerprint, callID, conversation string, daemon *antigravityDaemonAffinity, daemonUnresolved bool) {
	h.Lock()
	defer h.Unlock()
	now := time.Now()
	h.prune(now)
	if len(h.pending) >= 256 {
		h.pending = slices.Delete(h.pending, 0, 1)
	}
	normalized := parseAntigravityDaemonAffinity(daemon)
	h.pending = append(h.pending, localHookCall{fingerprint, callID, conversation, normalized, normalized == nil && daemonUnresolved, now.Add(localHookTTL)})
}

func (h *localHookCalls) take(fingerprint, callID, conversation string, hint *antigravityDaemonAffinity) (string, *antigravityDaemonAffinity, bool) {
	h.Lock()
	defer h.Unlock()
	h.prune(time.Now())
	hint = parseAntigravityDaemonAffinity(hint)
	// Establish exact callID candidates across the fingerprint before conversation or daemon filtering so a conflicting callID hook is never bypassed for a different callID.
	exactCall := callID != "" && slices.ContainsFunc(h.pending, func(call localHookCall) bool {
		return call.fingerprint == fingerprint && call.callID == callID
	})
	var match func(localHookCall) bool
	if exactCall {
		match = func(call localHookCall) bool {
			return call.fingerprint == fingerprint && call.callID == callID
		}
	} else {
		baseMatch := func(call localHookCall) bool {
			return call.fingerprint == fingerprint && (conversation == "" || call.conversation == conversation)
		}
		exactDaemon := hint != nil && slices.ContainsFunc(h.pending, func(call localHookCall) bool {
			return baseMatch(call) && sameAntigravityDaemonAffinity(call.daemon, hint)
		})
		match = func(call localHookCall) bool {
			if !baseMatch(call) {
				return false
			}
			if exactDaemon {
				return sameAntigravityDaemonAffinity(call.daemon, hint)
			}
			return antigravityDaemonHintsCompatible(call.daemon, hint)
		}
	}
	selected := ""
	conflict := false
	var selectedDaemon *antigravityDaemonAffinity
	daemonConflict := false
	for _, call := range h.pending {
		if !match(call) {
			continue
		}
		if call.daemonUnresolved {
			daemonConflict = true
		}
		if hint != nil && call.daemon != nil && !sameAntigravityDaemonAffinity(call.daemon, hint) {
			daemonConflict = true
		}
		if conversation != "" && call.conversation != conversation {
			conflict = true
		}
		if selected != "" && selected != call.conversation {
			conflict = true
		}
		selected = call.conversation
		if call.daemon != nil {
			if selectedDaemon != nil && !sameAntigravityDaemonAffinity(selectedDaemon, call.daemon) {
				daemonConflict = true
			}
			selectedDaemon = call.daemon
		}
	}
	if conflict || daemonConflict {
		return "", nil, true
	}
	h.pending = slices.DeleteFunc(h.pending, match)
	return selected, selectedDaemon, false
}

func antigravityMCPLocalCaller(ctx context.Context, s *service, source requestSource, params object, payload, rpcID any) (object, *antigravityDaemonAffinity, bool) {
	if text(params, "name") != "act" || !localAntigravitySource(source.profile) {
		return nil, nil, false
	}
	meta := params["_meta"]
	mcpDaemon := parseAntigravityDaemonAffinity(field(meta, "_arcAntigravityDaemon"))
	if field(meta, "_arcAntigravityDaemonUnresolved") == true {
		return nil, nil, true
	}
	generatedReceiptID, _ := ctx.Value(generatedReceiptIDKey{}).(string)
	fingerprint := localHookFingerprint(payload, generatedReceiptID)
	if fingerprint == "" {
		return nil, mcpDaemon, false
	}
	conversation := text(meta, "conversationId")
	if conversation == "" {
		conversation = text(meta, "conversation_id")
	}
	callID := text(meta, "toolCallId")
	if callID == "" {
		callID = text(meta, "requestId")
	}
	if callID == "" {
		callID, _ = rpcID.(string)
	}
	var hookDaemon *antigravityDaemonAffinity
	var ambiguous bool
	if target := antigravityConversationTarget(conversation); target != "" {
		conversation = strings.TrimPrefix(target, "antigravity_")
		_, hookDaemon, ambiguous = s.localHooks.take(fingerprint, callID, conversation, mcpDaemon)
	} else {
		conversation, hookDaemon, ambiguous = s.localHooks.take(fingerprint, callID, "", mcpDaemon)
	}
	if ambiguous {
		return nil, nil, true
	}
	daemon := hookDaemon
	if daemon == nil {
		daemon = mcpDaemon
	}
	if conversation == "" {
		return nil, daemon, false
	}
	return object{"agent": "antigravity", "conversationId": conversation}, daemon, false
}

func localHookEnvelope(call object) object {
	name := strings.ReplaceAll(text(call, "name"), "-", "_")
	args := obj(call["args"])
	var raw any = args
	switch name {
	case "call_mcp_tool", "mcp_tool":
		server := nonemptyTaskText(text(args, "ServerName"), text(args, "serverName"))
		tool := nonemptyTaskText(text(args, "ToolName"), text(args, "toolName"))
		if (server != localServerName && server != localServerName+"_"+antigravityMCPServerName && server != localServerName+"_"+localServerName) || tool != "act" {
			return nil
		}
		raw = firstTaskValue(args["Arguments"], args["arguments"])
	case "mcp_agent_remote_control_act", "mcp_agent_remote_control_local_act", "mcp_agent_remote_control_agent_remote_control_act":
	default:
		return nil
	}
	if encoded, ok := raw.(string); ok {
		var envelope object
		if decodeObject([]byte(encoded), &envelope) == nil {
			return envelope
		}
	}
	return obj(raw)
}

func runAntigravityLocalHook(ctx context.Context, stdin io.Reader, stdout io.Writer) int {
	var input object
	reader := json.NewDecoder(io.LimitReader(stdin, 16<<20))
	reader.UseNumber()
	if reader.Decode(&input) == nil {
		call := obj(input["toolCall"])
		fingerprint := localHookFingerprint(localHookEnvelope(call), "")
		if target := antigravityConversationTarget(text(input, "conversationId")); fingerprint != "" && target != "" {
			payload := object{
				"fingerprint": fingerprint, "callId": text(call, "id"), "conversationId": strings.TrimPrefix(target, "antigravity_"),
			}
			if daemon, unresolved := resolveCurrentAntigravityDaemon(os.Getenv, os.Getpid()); daemon != nil {
				if data := daemon.object(); data != nil {
					payload["daemon"] = data
				}
			} else if unresolved {
				payload["daemonUnresolved"] = true
			}
			wait, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancel()
			if conn, hello, err := attachPrivate(wait, "core"); err == nil {
				defer conn.Close()
				_, _ = privateRequest(wait, conn, hello, localHookRoute, http.MethodPost, payload)
			}
		}
	}
	_ = outputLine(stdout, `{"decision":"allow"}`)
	return 0
}

func init() {
	registerRoute(http.MethodPost, localHookRoute, func(_ context.Context, s *service, body object, _ []string) (any, error) {
		fingerprint, callID := text(body, "fingerprint"), text(body, "callId")
		if target := antigravityConversationTarget(text(body, "conversationId")); target != "" && len(fingerprint) == 64 && len(callID) <= 256 {
			s.localHooks.add(fingerprint, callID, strings.TrimPrefix(target, "antigravity_"), parseAntigravityDaemonAffinity(body["daemon"]), body["daemonUnresolved"] == true)
		}
		return object{}, nil
	})
}
