package core

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/whzxc/agent-remote-control/internal/platform"
)

func claudeDesktopDataDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	if operatingSystem == "windows" {
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		return []string{filepath.Join(appData, "Claude"), filepath.Join(appData, "Claude-3p")}
	}
	if operatingSystem == "darwin" {
		base := filepath.Join(home, "Library", "Application Support")
		return []string{filepath.Join(base, "Claude"), filepath.Join(base, "Claude-3p")}
	}
	return nil
}

func claudeDesktopInstalled() bool {
	if operatingSystem == "linux" || fixtureAgentDir != "" || useFixtureAgentTransport || fixtureUsesDesktop != nil {
		return false
	}
	home, _ := os.UserHomeDir()
	if operatingSystem == "darwin" {
		candidates := []string{"/Applications/Claude.app"}
		if home != "" {
			candidates = append(candidates, filepath.Join(home, "Applications", "Claude.app"))
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				return true
			}
		}
		return false
	}
	if operatingSystem == "windows" {
		for _, item := range []struct{ env, rel string }{
			{"LOCALAPPDATA", filepath.Join("AnthropicClaude", "claude.exe")},
			{"LOCALAPPDATA", filepath.Join("Programs", "Claude", "Claude.exe")},
			{"ProgramFiles", filepath.Join("Claude", "Claude.exe")},
			{"ProgramFiles(x86)", filepath.Join("Claude", "Claude.exe")},
		} {
			if base := os.Getenv(item.env); base != "" && discoverAgentExecutable(filepath.Join(base, item.rel)) != "" {
				return true
			}
		}
	}
	return false
}

func claudeDesktopSessionImported(sessionID string) bool {
	if uuid.Validate(sessionID) != nil {
		return false
	}
	for _, base := range claudeDesktopDataDirs() {
		pattern := filepath.Join(base, "claude-code-sessions", "*", "*", "local_"+sessionID+".json")
		if matches, err := filepath.Glob(pattern); err == nil && len(matches) > 0 {
			return true
		}
	}
	return false
}

func syncClaudeDesktopSession(ctx context.Context, sessionID string, allowLaunch bool) {
	if uuid.Validate(sessionID) != nil || !claudeDesktopInstalled() || claudeDesktopSessionImported(sessionID) {
		return
	}
	wait, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if !claudeDesktopRunning(wait) && !allowLaunch {
		return
	}
	if err := openClaudeDesktopURL(wait, "claude://resume?session="+sessionID, true); err != nil {
		recordLog("WARN", "Claude Desktop session sync: "+err.Error(), nil)
	}
}

func nativeAgentNavigation(agent, task string) any {
	if uuid.Validate(task) != nil || operatingSystem == "linux" {
		return nil
	}
	if agent == "codex" && desktopCodexBinary() != "" {
		return object{"taskId": task}
	}
	if agent == "claude" && claudeDesktopInstalled() {
		return object{"taskId": task}
	}
	return nil
}

func openNativeAgentTask(ctx context.Context, s *service, body object) (any, error) {
	agent, task := text(body, "agent"), text(body, "taskId")
	if _, exists := nativeAgentDriverByID(agent); !exists {
		return nil, errors.New("UNKNOWN_AGENT")
	}
	if uuid.Validate(task) != nil {
		return nil, errors.New("AGENT_TASK_OPEN_UNSUPPORTED_OR_INVALID_ID")
	}
	if agent == "claude" {
		if !claudeDesktopInstalled() {
			return nil, errors.New("AGENT_TASK_OPEN_UNSUPPORTED_OR_INVALID_ID")
		}
		sessionID := task
		if s != nil {
			if state, err := s.nativeAgentTask("claude", task); err == nil {
				if nativeID := text(state, "sessionId"); uuid.Validate(nativeID) == nil {
					sessionID = nativeID
				}
			}
		}
		url := "claude://resume?session=" + sessionID
		if err := openClaudeDesktopURL(ctx, url, false); err != nil {
			return nil, err
		}
		return object{"state": "opened", "url": url}, nil
	}
	if agent == "antigravity" && operatingSystem != "linux" {
		binary := antigravityAgentAPIBinary()
		if binary == "" {
			return nil, errors.New("AGENT_TASK_OPEN_UNSUPPORTED_OR_INVALID_ID")
		}
		if err := openAntigravityDesktop(ctx, binary); err != nil {
			return nil, err
		}
		return object{"state": "opened", "target": "desktop"}, nil
	}
	if agent != "codex" {
		return nil, errors.New("AGENT_TASK_OPEN_UNSUPPORTED_OR_INVALID_ID")
	}
	url := "codex://threads/" + task
	if fixtureUsesDesktop == nil && reopenNativeDesktopTask != nil {
		status, err := desktopHandbackObservation(task)
		if err != nil {
			return nil, err
		}
		if reopened, err := reopenNativeDesktopTask(ctx, s, task, status); err != nil {
			return nil, err
		} else if reopened {
			return object{"state": "opened", "url": url}, nil
		}
	}
	if err := openNativeDesktopURL(ctx, url); err != nil {
		return nil, err
	}
	return object{"state": "opened", "url": url}, nil
}

func nativeLocalAgentLauncher(ctx context.Context, binary, suffix string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return errors.New("HOME_NOT_FOUND")
	}
	if operatingSystem == "windows" {
		return openWindowsNativeAgentLauncher(home, binary, suffix)
	}
	dir := filepath.Join(root(), "agents", "launchers")
	if err := platform.PrivateDir(dir); err != nil {
		return err
	}
	script := filepath.Join(dir, id()+".command")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	content := "#!/bin/zsh -l\n/bin/rm -f -- " + quote(script) + "\ncd -- " + quote(home) + " || exit 1\n" + quote(binary) + suffix + "\n"
	if err := os.WriteFile(script, []byte(content), 0700); err != nil {
		return err
	}
	_, err = commandOutput(ctx, "/usr/bin/open", script)
	if err != nil {
		_ = os.Remove(script)
	}
	return err
}

func openNativeClaudeLogin(ctx context.Context) (any, error) {
	if operatingSystem == "linux" {
		return object{"command": "claude auth login"}, nil
	}
	binary := discoverAgentExecutable("claude")
	if binary == "" {
		return nil, errors.New("AGENT_NOT_INSTALLED")
	}
	if err := nativeLocalAgentLauncher(ctx, binary, " auth login"); err != nil {
		return nil, err
	}
	return object{"opened": true, "target": "terminal"}, nil
}

func setupReadNotification(thread, turn string) (any, error) {
	return readNotification(context.Background(), thread, turn, "")
}

func setupOpenClaudeLogin(ctx context.Context, _ *service) error {
	_, err := openNativeClaudeLogin(ctx)
	return err
}

func init() {
	registerRoute(http.MethodPost, "tasks/open", func(ctx context.Context, s *service, body object, _ []string) (any, error) {
		return openNativeAgentTask(ctx, s, body)
	})
	registerRoute(http.MethodPost, "agents/open", func(ctx context.Context, _ *service, body object, _ []string) (any, error) {
		return openNativeAgentInteractive(ctx, text(body, "agent"))
	})
	registerOperation("task_open", func(ctx context.Context, request operationRequest) (any, error) {
		return openNativeAgentTask(ctx, request.service, object{"agent": request.args["agent"], "taskId": request.args["id"]})
	}, nil)
}

func openNativeAgentInteractive(ctx context.Context, agent string) (any, error) {
	if operatingSystem == "linux" {
		return nil, errors.New("TERMINAL_UNSUPPORTED: headless Linux cannot open a terminal or Codex Desktop; run the Agent CLI in your own terminal.")
	}
	if agent == "codex" {
		if err := openNativeDesktopURL(ctx, ""); err != nil {
			return nil, err
		}
		return object{"opened": true, "target": "desktop"}, nil
	}
	var binary string
	if agent == "claude" {
		binary = discoverAgentExecutable("claude")
	} else if driver, exists := nativeAgentDriverByID(agent); exists {
		binary = driver.discover(ctx).binary
	} else {
		return nil, errors.New("UNKNOWN_AGENT")
	}
	if binary == "" {
		return nil, errors.New("AGENT_NOT_INSTALLED")
	}
	if agent == "antigravity" && antigravityAgentAPI(binary) {
		if err := openAntigravityDesktop(ctx, binary); err != nil {
			return nil, err
		}
		return object{"opened": true, "target": "desktop"}, nil
	}
	if err := nativeLocalAgentLauncher(ctx, binary, ""); err != nil {
		return nil, err
	}
	return object{"opened": true, "target": "terminal"}, nil
}

func openAntigravityDesktop(ctx context.Context, agentAPI string) error {
	if operatingSystem == "darwin" {
		_, err := commandOutput(ctx, "/usr/bin/open", "-a", "Antigravity")
		return err
	}
	paths := []string{}
	bin := filepath.Dir(agentAPI)
	if strings.EqualFold(filepath.Base(bin), "bin") && strings.EqualFold(filepath.Base(filepath.Dir(bin)), "resources") {
		paths = append(paths, filepath.Join(bin, "..", "..", "Antigravity.exe"))
	}
	for _, key := range []string{"LOCALAPPDATA", "ProgramFiles", "ProgramFiles(x86)"} {
		if dir := os.Getenv(key); dir != "" {
			if key == "LOCALAPPDATA" {
				dir = filepath.Join(dir, "Programs")
			}
			paths = append(paths, filepath.Join(dir, "Antigravity", "Antigravity.exe"))
		}
	}
	for _, path := range paths {
		if binary := discoverAgentExecutable(path); binary != "" {
			cmd := nativeCommand(context.WithoutCancel(ctx), binary)
			if err := cmd.Start(); err != nil {
				return err
			}
			return cmd.Process.Release()
		}
	}
	return errors.New("ANTIGRAVITY_DESKTOP_NOT_INSTALLED")
}
