//go:build unix

package platform

import "os/exec"

func ConfigureCommand(_ *exec.Cmd) {}

func ConfigureAgentCommand(_ *exec.Cmd) error { return nil }

func DecodeOEM(_ []byte) (string, bool) { return "", false }
