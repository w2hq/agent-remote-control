package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/whzxc/agent-remote-control/internal/canonjson"
	"github.com/whzxc/agent-remote-control/internal/platform"
)

func number(value any) int {
	switch n := value.(type) {
	case int:
		return n
	case float64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return -1
		}
		return int(i)
	default:
		return -1
	}
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return canonjson.Unmarshal(data, value)
}

func writeJSON(path string, value any) error {
	data, err := canonjson.Marshal(value)
	if err != nil {
		return err
	}
	return writePrivate(path, data)
}

func writeExternalJSON(path string, value any) error {
	data, err := canonjson.Marshal(value)
	if err != nil {
		return err
	}
	return writeExternalPrivate(path, data)
}

func writePrivate(path string, data []byte) error {
	return writeDesktopFile(path, data, true)
}

func writeExternalPrivate(path string, data []byte) error {
	return writeDesktopFile(path, data, false)
}

func writeDesktopFile(path string, data []byte, privateParent bool) error {
	dir := filepath.Dir(path)
	if privateParent {
		if err := platform.PrivateDir(dir); err != nil {
			return err
		}
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	temp := filepath.Join(dir, "."+filepath.Base(path)+"-"+uuid.NewString()+".tmp")
	var (
		file *os.File
		err  error
	)
	if privateParent {
		file, err = os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	} else {
		file, err = platform.CreatePrivateFile(temp)
	}
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return platform.ReplaceFile(temp, path)
}
