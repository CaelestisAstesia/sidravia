//go:build windows

// Package winproc implements Windows mechanisms, not update policy.
package winproc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var ErrPeer = errors.New("update peer identity could not be confirmed")

type Process struct {
	handle    windows.Handle
	PID       uint32
	Created   uint64
	Path      string
	SID       string
	Integrity uint32
}

func Observe(pid uint32) (*Process, error) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, err
	}
	p := &Process{handle: h, PID: pid}
	fail := func(err error) (*Process, error) { p.Close(); return nil, err }
	p.Created, err = CreationTime(h)
	if err != nil {
		return fail(err)
	}
	p.Path, err = executablePath(h)
	if err != nil {
		return fail(err)
	}
	var token windows.Token
	if err = windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return fail(err)
	}
	defer token.Close()
	u, err := token.GetTokenUser()
	if err != nil {
		return fail(err)
	}
	p.SID = u.User.Sid.String()
	var needed uint32
	err = windows.GetTokenInformation(token, windows.TokenIntegrityLevel, nil, 0, &needed)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || needed < uint32(unsafe.Sizeof(windows.Tokenmandatorylabel{})) {
		return fail(ErrPeer)
	}
	buf := make([]byte, needed)
	if err = windows.GetTokenInformation(token, windows.TokenIntegrityLevel, &buf[0], needed, &needed); err != nil {
		return fail(err)
	}
	label := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&buf[0]))
	sid := label.Label.Sid
	if sid.SubAuthorityCount() == 0 {
		return fail(ErrPeer)
	}
	p.Integrity = sid.SubAuthority(uint32(sid.SubAuthorityCount() - 1))
	if token.IsElevated() || p.Integrity != 0x2000 /* SECURITY_MANDATORY_MEDIUM_RID */ {
		return fail(ErrPeer)
	}
	return p, nil
}

// ExecutablePath reads the image path using query-only process access.
func ExecutablePath(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	path, err := executablePath(h)
	return path, errors.Join(err, windows.CloseHandle(h))
}

func executablePath(h windows.Handle) (string, error) {
	name := make([]uint16, 32768)
	n := uint32(len(name))
	if err := windows.QueryFullProcessImageName(h, 0, &name[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(name[:n]), nil
}

func (p *Process) Close() error { return windows.CloseHandle(p.handle) }
func (p *Process) Wait(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		result, err := windows.WaitForSingleObject(p.handle, 0)
		if err != nil {
			return err
		}
		if result == windows.WAIT_OBJECT_0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// CreationTime reads the exact process creation FILETIME from a queried handle.
func CreationTime(h windows.Handle) (uint64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

// OpenGeneration returns a handle to the live process with the requested
// creation time. Validation and future waits refer to this same handle.
func OpenGeneration(pid uint32, created uint64) (windows.Handle, error) {
	if pid == 0 || created == 0 {
		return 0, ErrPeer
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	actual, err := CreationTime(h)
	if err != nil || actual != created {
		return 0, errors.Join(err, windows.CloseHandle(h))
	}
	p := &Process{handle: h}
	exited, err := p.PollExit()
	if err != nil || exited {
		return 0, errors.Join(err, p.Close())
	}
	return h, nil
}

// GenerationRunning checks only the recorded generation's liveness. An exited
// process can remain addressable while another component still holds a handle.
func GenerationRunning(pid uint32, created uint64) (bool, error) {
	h, err := OpenGeneration(pid, created)
	if h == 0 {
		return false, err
	}
	return true, windows.CloseHandle(h)
}

// StartApplication restores an ordinary application in the caller's job
// context. The short host does not own that job, so its exit does not terminate
// the child. This does not bypass job limits or provide installer handoff.
func StartApplication(path string, args ...string) (*exec.Cmd, error) {
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func FileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ImageRunning checks the identity of processes with a matching executable
// name. An inaccessible candidate cannot establish that the image is unused.
func ImageRunning(path string) (bool, error) {
	target, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	name := filepath.Base(path)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(h, &entry); err == nil; err = windows.Process32Next(h, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), name) {
			continue
		}
		image, queryErr := ExecutablePath(entry.ProcessID)
		if errors.Is(queryErr, windows.ERROR_INVALID_PARAMETER) {
			continue
		} // Exited after the snapshot.
		if queryErr != nil {
			return false, queryErr
		}
		file, statErr := os.Stat(image)
		if statErr != nil {
			return false, statErr
		}
		if os.SameFile(target, file) {
			return true, nil
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, nil
	}
	return false, err
}

func ParentPID(pid uint32) (uint32, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(h, &entry); err == nil; err = windows.Process32Next(h, &entry) {
		if entry.ProcessID == pid {
			return entry.ParentProcessID, nil
		}
	}
	return 0, ErrPeer
}

// StartIndependent requires the caller to have verified the installer artifact.
// If a job does not allow breakaway, it fails before any application is stopped.
func StartIndependent(path string, args ...string) (*exec.Cmd, error) {
	var inJob int32
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
	ok, _, err := proc.Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob)))
	if ok == 0 {
		return nil, fmt.Errorf("observe process job: %w", err)
	}
	flags := uint32(0)
	if inJob != 0 {
		flags = windows.CREATE_BREAKAWAY_FROM_JOB
	}
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// ExitCode is meaningful only after Wait has confirmed process termination.
func (p *Process) ExitCode() (uint32, error) {
	var code uint32
	err := windows.GetExitCodeProcess(p.handle, &code)
	return code, err
}

// PollExit observes the exact retained process and reports query failure.
func (p *Process) PollExit() (bool, error) {
	status, err := windows.WaitForSingleObject(p.handle, 0)
	if err != nil {
		return false, err
	}
	switch status {
	case windows.WAIT_OBJECT_0:
		return true, nil
	case uint32(windows.WAIT_TIMEOUT):
		return false, nil
	default:
		return false, fmt.Errorf("unexpected process wait result: %d", status)
	}
}

// Running is for callers that can reject both exit and observation failure.
func (p *Process) Running() bool {
	exited, err := p.PollExit()
	return err == nil && !exited
}
func ObserveParent() (*Process, error) {
	pid, err := ParentPID(uint32(os.Getpid()))
	if err != nil {
		return nil, err
	}
	return Observe(pid)
}

// DescendsFrom proves a live, exact-generation recovery owner in a bounded
// process tree. A copied environment token in a sibling terminal is insufficient.
func DescendsFrom(pid, owner uint32, created uint64) error {
	for depth := 0; depth < 32 && pid != 0; depth++ {
		p, err := Observe(pid)
		if err != nil {
			return err
		}
		if p.PID == owner {
			exited, waitErr := p.PollExit()
			p.Close()
			if p.Created == created && !exited && waitErr == nil {
				return nil
			}
			return errors.Join(ErrPeer, waitErr)
		}
		p.Close()
		next, err := ParentPID(pid)
		if err != nil || next == pid {
			return ErrPeer
		}
		pid = next
	}
	return ErrPeer
}

func StartApplicationEnvironment(path string, args, env []string) (*exec.Cmd, error) {
	return StartApplicationWithLog(path, args, env, nil)
}

// StartApplicationWithLog gives the child its own reference to the log file.
func StartApplicationWithLog(path string, args, env []string, log *os.File) (*exec.Cmd, error) {
	cmd := exec.Command(path, args...)
	cmd.Env = env
	if log != nil {
		cmd.Stdout, cmd.Stderr = log, log
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}
