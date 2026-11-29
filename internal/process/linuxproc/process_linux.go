//go:build linux

// Package linuxproc pins same-user local processes by pidfd. It never signals by
// numeric PID, chooses user intent, or owns product execution state.
package linuxproc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var ErrPeer = errors.New("Linux update process identity unavailable or changed")

type Process struct {
	PID        int
	Start      string
	Executable string
	fd         int
	owned      bool
}

func openProcess(pid int) (*Process, error) {
	if pid <= 0 {
		return nil, ErrPeer
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, err
	}
	return &Process{PID: pid, fd: fd, owned: true}, nil
}

func Observe(pid int) (*Process, error) {
	p, err := openProcess(pid)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Process, error) { return nil, errors.Join(err, p.Close()) }
	directory := filepath.Join("/proc", strconv.Itoa(pid))
	info, err := os.Stat(directory)
	if err != nil {
		return fail(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return fail(ErrPeer)
	}
	start, err := processStart(pid)
	if err != nil {
		return fail(err)
	}
	exe, err := os.Readlink(filepath.Join(directory, "exe"))
	if err != nil {
		return fail(err)
	}
	p.Start, p.Executable = start, exe
	alive, err := p.Running()
	if err != nil || !alive {
		return fail(errors.Join(ErrPeer, err))
	}
	return p, nil
}
func (p *Process) Close() error {
	if p == nil || !p.owned || p.fd < 0 {
		return nil
	}
	err := unix.Close(p.fd)
	p.fd = -1
	p.owned = false
	return err
}
func (p *Process) Running() (bool, error) {
	if p == nil || !p.owned || p.fd < 0 {
		return false, ErrPeer
	}
	poll := []unix.PollFd{{Fd: int32(p.fd), Events: unix.POLLIN}}
	_, err := unix.Poll(poll, 0)
	if err != nil {
		return false, err
	}
	if poll[0].Revents&(unix.POLLNVAL|unix.POLLERR) != 0 {
		return false, ErrPeer
	}
	return poll[0].Revents == 0, nil
}
func (p *Process) Wait(ctx context.Context) error {
	if p == nil || !p.owned || p.fd < 0 {
		return ErrPeer
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		poll := []unix.PollFd{{Fd: int32(p.fd), Events: unix.POLLIN}}
		_, err := unix.Poll(poll, 50)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if poll[0].Revents&(unix.POLLNVAL|unix.POLLERR) != 0 {
			return ErrPeer
		}
		if poll[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0 {
			return nil
		}
	}
}
func processStart(pid int) (string, error) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", err
	}
	at := strings.LastIndexByte(string(data), ')')
	if at < 0 {
		return "", ErrPeer
	}
	const startTimeField = 19
	fields := strings.Fields(string(data)[at+1:])
	if len(fields) <= startTimeField {
		return "", ErrPeer
	}
	start := fields[startTimeField]
	if _, err := strconv.ParseUint(start, 10, 64); err != nil {
		return "", ErrPeer
	}
	return start, nil
}

// ObserveGeneration pins a live process with the requested kernel start ticks.
// The caller owns the returned process and may use its PID, Start and wait
// methods. A missing, exited or changed generation returns nil without error.
func ObserveGeneration(pid int, start string) (*Process, error) {
	if start == "" {
		return nil, ErrPeer
	}
	p, err := openProcess(pid)
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	actual, err := processStart(pid)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
		return nil, p.Close()
	}
	if err != nil || actual != start {
		return nil, errors.Join(err, p.Close())
	}
	p.Start = actual
	alive, err := p.Running()
	if err != nil || !alive {
		return nil, errors.Join(err, p.Close())
	}
	return p, nil
}

// GenerationRunning observes only liveness/start ticks; restricted executable
// links do not turn an unknown peer into a claimed-dead coordinator.
func GenerationRunning(pid int, start string) (bool, error) {
	p, err := ObserveGeneration(pid, start)
	if p == nil {
		return false, err
	}
	return true, p.Close()
}
