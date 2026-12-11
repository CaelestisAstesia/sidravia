//go:build sidravia_scm_pipe_probe

// The standalone test bridge is never compiled into the distributed client.
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"time"

	"sidravia/internal/background/winservice"
)

var (
	buildID        = "windows-pipe-ctl-probe"
	productVersion = "0.8.0-probe"
)

func main() {
	if len(os.Args) != 1 || connect() != nil {
		os.Exit(1)
	}
}

func connect() error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	target, found, err := winservice.FindReadOnlyPipe()
	if err != nil || !found {
		return errors.New("protected read-only service unavailable")
	}
	pipe, _, err := target.Dial(ctx, buildID, productVersion)
	if err != nil {
		return err
	}
	defer pipe.Close()
	// Readiness belongs to the private parent-child pipe, before the buffered
	// stream of unchanged length-prefixed IPC frames.
	ready := []byte("windows-pipe-probe-ready")
	frame := binary.BigEndian.AppendUint32(nil, uint32(len(ready)))
	frame = append(frame, ready...)
	if n, err := os.Stdout.Write(frame); err != nil || n != len(frame) {
		return errors.Join(io.ErrShortWrite, err)
	}
	done := make(chan error, 2)
	go func() { _, err := io.Copy(pipe, os.Stdin); done <- err }()
	go func() { _, err := io.Copy(os.Stdout, pipe); done <- err }()
	// Closing the OS process releases its private stdio ends even if the
	// other copy is still waiting for its parent. The network pipe is owned
	// here and closes before main exits.
	return <-done
}
