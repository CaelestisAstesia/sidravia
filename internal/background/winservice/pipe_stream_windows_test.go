package winservice

import (
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

type pipeProbeFile interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

type pipeStreamProbe struct {
	pipeProbeFile
	handle windows.Handle
	once   sync.Once
	err    error
}

func openPipeStreamProbe(t *testing.T, handle windows.Handle) *pipeStreamProbe {
	t.Helper()
	file, err := winio.NewOpenFile(handle)
	if err != nil {
		windows.CloseHandle(handle)
		t.Fatalf("attach exact client pipe handle to IOCP: %v", err)
	}
	stream, ok := file.(pipeProbeFile)
	if !ok {
		file.Close()
		t.Fatal("pinned go-winio raw file does not expose separate deadlines")
	}
	return &pipeStreamProbe{pipeProbeFile: stream, handle: handle}
}

func (stream *pipeStreamProbe) setDeadline(deadline time.Time) error {
	return errors.Join(stream.SetReadDeadline(deadline), stream.SetWriteDeadline(deadline))
}

func (stream *pipeStreamProbe) Close() error {
	stream.once.Do(func() { stream.err = stream.pipeProbeFile.Close() })
	return stream.err
}

func (stream *pipeStreamProbe) transfer(want byte, write bool) error {
	if write {
		n, err := stream.Write([]byte{want})
		if err == nil && n != 1 {
			return io.ErrShortWrite
		}
		return err
	}
	var data [1]byte
	if _, err := io.ReadFull(stream, data[:]); err != nil {
		return err
	}
	if data[0] != want {
		return errors.New("unexpected synthetic pipe data")
	}
	return nil
}

func (stream *pipeStreamProbe) checkDisconnected(t *testing.T) {
	t.Helper()
	if err := stream.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var stale [1]byte
	n, err := stream.Read(stale[:])
	if n != 0 || !(errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_NO_DATA)) {
		t.Fatalf("old stream survived service replacement: bytes=%d err=%v", n, err)
	}
}

func (stream *pipeStreamProbe) checkDeadlineAndClose(t *testing.T) {
	t.Helper()
	if err := stream.SetReadDeadline(time.Now().Add(120 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var idle [1]byte
	started := time.Now()
	n, err := stream.Read(idle[:])
	if n != 0 || !errors.Is(err, winio.ErrTimeout) || time.Since(started) > 2*time.Second {
		t.Fatalf("short deadline on silent stream: bytes=%d err=%v elapsed=%s", n, err, time.Since(started))
	}
	if err := stream.setDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}

	readStarted := make(chan struct{})
	readDone := make(chan error, 1)
	go func() {
		close(readStarted)
		var blocked [1]byte
		_, err := stream.Read(blocked[:])
		readDone <- err
	}()
	writeStarted := make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		// The service has finished its exchange and is deliberately idle.
		// This exceeds the fixture's 1 KiB input buffer.
		payload := make([]byte, 2<<20)
		close(writeStarted)
		_, err := stream.Write(payload)
		writeDone <- err
	}()
	<-readStarted
	<-writeStarted
	select {
	case err := <-readDone:
		t.Fatalf("read returned before Close with reset deadline: %v", err)
	case err := <-writeDone:
		t.Fatalf("write returned before Close with reset deadline: %v", err)
	case <-time.After(60 * time.Millisecond):
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- stream.Close() }()
	select {
	case err := <-readDone:
		if !errors.Is(err, winio.ErrFileClosed) {
			t.Fatalf("read canceled by Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not unblock the outstanding read")
	}
	select {
	case err := <-writeDone:
		if !errors.Is(err, winio.ErrFileClosed) {
			t.Fatalf("write canceled by Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not unblock the outstanding write")
	}
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not finish after read cancellation")
	}
	stream.checkRelease(t)
	t.Log("raw_client_mask=0x100083 stream_reply=received deadline=timed_out_reset close=unblocked_read_write old_fresh_handles=distinct closed_handles=invalid")
}

func (stream *pipeStreamProbe) checkRelease(t *testing.T) {
	t.Helper()
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := windows.GetFileType(stream.handle); !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		t.Fatalf("the stream owner did not release its raw pipe handle: %v", err)
	}
}
