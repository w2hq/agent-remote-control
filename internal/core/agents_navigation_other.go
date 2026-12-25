//go:build !windows

package core

import (
	"context"
	"errors"
	"os/exec"
)

func openWindowsNativeAgentLauncher(_, _, _ string) error {
	return errors.New("UNSUPPORTED_PLATFORM")
}

func claudeDesktopRunning(ctx context.Context) bool {
	if operatingSystem != "darwin" {
		return false
	}
	return exec.CommandContext(ctx, "/usr/bin/pgrep", "-x", "Claude").Run() == nil
}

func openClaudeDesktopURL(ctx context.Context, url string, background bool) error {
	if operatingSystem != "darwin" {
		return errors.New("UNSUPPORTED_PLATFORM")
	}
	args := []string{}
	if background {
		args = append(args, "-g")
	}
	args = append(args, url)
	return exec.CommandContext(ctx, "/usr/bin/open", args...).Run()
}
