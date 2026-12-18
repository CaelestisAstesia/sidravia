package main

import (
	"errors"
	"io"
)

// Whoever observes EOF first ends the connection. Close both private OS
// pipes as well as the service handle to release a blocked read or write.
func relayServiceStream(in io.ReadCloser, out io.WriteCloser, stream io.ReadWriteCloser) error {
	done := make(chan error, 2)
	go func() { _, err := io.Copy(stream, in); done <- err }()
	go func() { _, err := io.Copy(out, stream); done <- err }()
	first := <-done
	err := errors.Join(first, stream.Close(), in.Close(), out.Close())
	<-done
	return err
}
