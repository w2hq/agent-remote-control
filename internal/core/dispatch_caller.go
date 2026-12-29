package core

import (
	"context"
	"os"
	"strings"
)

func dispatchCallerFromEnvironment(read func(string) string) object {
	var caller object
	for _, profile := range agentProfiles {
		if profile.callerEnv == "" {
			continue
		}
		conversation := read(profile.callerEnv)
		if strings.TrimSpace(conversation) == "" || conversation == "unknown" {
			continue
		}
		if caller != nil {
			return nil
		}
		caller = object{"agent": profile.id, "conversationId": conversation}
	}
	return caller
}

func validatedDispatchCaller(value any) any {
	agent, conversation := text(value, "agent"), text(value, "conversationId")
	if strings.TrimSpace(conversation) == "" || conversation == "unknown" || knownAgentProfile(agent).callerEnv == "" {
		return nil
	}
	return object{"agent": agent, "conversationId": conversation}
}

func attachDispatchCaller(ctx context.Context, row object) {
	if caller := obj(ctx.Value(&localControlCallerKey)); caller != nil {
		row["caller"] = caller
	}
	if daemon := localAntigravityDaemon(ctx); daemon != nil {
		if data := daemon.object(); data != nil {
			row["localDaemon"] = data
		}
	}
	if localAntigravityAmbiguous(ctx) {
		row["localDaemonAmbiguous"] = true
	}
}

func cliDispatchRequest(op string, args object) object {
	body := object{"op": op, "args": args}
	if localCallerOperation(op) || op == "messages" || op == "message_send" {
		if caller := dispatchCallerFromEnvironment(os.Getenv); caller != nil {
			body["caller"] = caller
		}
	}
	if localCallerOperation(op) || op == "notify_control" {
		if daemon, unresolved := resolveCurrentAntigravityDaemon(os.Getenv, os.Getpid()); daemon != nil {
			if data := daemon.object(); data != nil {
				body["localDaemon"] = data
			}
		} else if unresolved {
			body["localDaemonUnresolved"] = true
		}
	}
	return body
}
