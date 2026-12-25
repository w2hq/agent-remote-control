package core

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"github.com/google/uuid"
)

func openWindowsNativeAgentLauncher(home, executable, suffix string) error {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	script := "Set-Location -LiteralPath " + quote(home) + "; & " + quote(executable) + suffix
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	command := exec.Command("powershell.exe", "-NoLogo", "-NoExit", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x10}
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}

func claudeDesktopRunning(_ context.Context) bool {
	rows, err := listWindowsProcesses()
	if err != nil {
		return false
	}
	for _, row := range rows {
		if !strings.EqualFold(row.exeName, "Claude.exe") {
			continue
		}
		exePath := strings.ToLower(windowsProcessExecutable(row.pid))
		if strings.Contains(exePath, `\anthropicclaude\`) || strings.Contains(exePath, `\claude\claude.exe`) {
			return true
		}
	}
	return false
}

func openClaudeDesktopURL(ctx context.Context, rawURL string, _ bool) error {
	const prefix = "claude://resume?session="
	sessionID, ok := strings.CutPrefix(rawURL, prefix)
	if !ok || uuid.Validate(sessionID) != nil {
		return errors.New("INVALID_CLAUDE_DESKTOP_URL")
	}
	comSpec := nonemptyTaskText(os.Getenv("ComSpec"), "cmd.exe")
	if !filepath.IsAbs(comSpec) {
		comSpec = "cmd.exe"
	}
	return exec.CommandContext(ctx, comSpec, "/d", "/s", "/c", "start", "", rawURL).Run()
}
