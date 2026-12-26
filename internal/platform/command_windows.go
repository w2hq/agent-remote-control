package platform

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ConfigureCommand(command *exec.Cmd) {
	if command.SysProcAttr == nil {
		command.SysProcAttr = &syscall.SysProcAttr{}
	}
	command.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// Keep the original program and arguments through task-host transport. Only
// the process starting the agent can set the Windows command line verbatim.
func ConfigureAgentCommand(command *exec.Cmd) error {
	ConfigureCommand(command)
	ext := strings.ToLower(filepath.Ext(command.Path))
	if ext != ".cmd" && ext != ".bat" {
		return nil
	}
	if !filepath.IsAbs(command.Path) {
		return errors.New("UNSAFE_WINDOWS_LAUNCH_ARGUMENT")
	}
	words := make([]string, 0, len(command.Args))
	for _, value := range append([]string{command.Path}, command.Args[1:]...) {
		if strings.ContainsAny(value, "\"%!&|<>^") || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return errors.New("UNSAFE_WINDOWS_LAUNCH_ARGUMENT")
		}
		words = append(words, `"`+value+`"`)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	command.Path = filepath.Join(system, "cmd.exe")
	// cmd /s strips the outer quotes. Go's default argv escaping would
	// introduce literal backslashes before the inner quotes.
	command.SysProcAttr.CmdLine = `cmd.exe /d /v:off /s /c "` + strings.Join(words, " ") + `"`
	return nil
}

var multiByteToWide = windows.NewLazySystemDLL("kernel32.dll").NewProc("MultiByteToWideChar")

func DecodeOEM(data []byte) (string, bool) {
	if len(data) == 0 || len(data) > 1<<31-1 {
		return "", false
	}
	wide := make([]uint16, len(data))
	const oemCP = 1
	n, _, _ := multiByteToWide.Call(oemCP, 0, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)),
		uintptr(unsafe.Pointer(&wide[0])), uintptr(len(wide)))
	if n == 0 {
		return "", false
	}
	return string(utf16.Decode(wide[:n])), true
}
