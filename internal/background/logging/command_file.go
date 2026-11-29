package logging

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"sidravia/internal/background/logging/internal/protection"
)

// commandFile serializes append and rotation across short-lived callers.
// No process holds a segment open while another process may rotate it.
type commandFile struct {
	path     string
	fallback io.Writer
}

func (w commandFile) Write(record []byte) (int, error) {
	n, err := w.append(record)
	if err != nil && n == 0 {
		return w.fallback.Write(record)
	}
	return n, err
}

func (w commandFile) append(record []byte) (int, error) {
	policy, err := protection.New()
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(w.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return 0, err
	}
	if err := policy.Directory(dir); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(100 * time.Millisecond)
	var unlock func()
	for {
		unlock, err = lockCommandFile(w.path + ".lock")
		if err == nil {
			break
		}
		if !errors.Is(err, errCommandFileBusy) || !time.Now().Before(deadline) {
			return 0, err
		}
		time.Sleep(5 * time.Millisecond)
	}
	defer unlock()
	file, err := prepareDaemonLogWith(w.path, defaultDaemonLogOperations(policy))
	if err != nil {
		return 0, err
	}
	n, err := file.Write(record)
	return n, errors.Join(err, file.Close())
}

var errCommandFileBusy = errors.New("command log is in use")
