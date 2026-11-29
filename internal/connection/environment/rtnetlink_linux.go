//go:build linux

package environment

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func subscribeLinuxNetworkChanges(context.Context) (networkChanges, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return networkChanges{}, fmt.Errorf("open rtnetlink socket: %w", err)
	}
	socket := os.NewFile(uintptr(fd), "rtnetlink")
	address := &unix.SockaddrNetlink{
		Family: unix.AF_NETLINK,
		Groups: unix.RTMGRP_LINK | unix.RTMGRP_IPV4_IFADDR | unix.RTMGRP_IPV4_ROUTE,
	}
	if err := unix.Bind(fd, address); err != nil {
		return networkChanges{stop: socket.Close}, fmt.Errorf("bind rtnetlink socket: %w", err)
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return networkChanges{stop: socket.Close}, fmt.Errorf("poll rtnetlink socket: %w", err)
	}

	changed := make(chan struct{}, 1)
	failed := make(chan error, 1)
	closing := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Recvfrom consumes one datagram. The sender address establishes
		// kernel origin, and no message payload is needed to invalidate
		// the snapshot.
		var data [1]byte
		for {
			var sender unix.Sockaddr
			var readErr error
			err := raw.Read(func(fd uintptr) bool {
				for {
					_, sender, readErr = unix.Recvfrom(int(fd), data[:], 0)
					if readErr != unix.EINTR {
						return readErr != unix.EAGAIN
					}
				}
			})
			switch {
			case err != nil:
				select {
				case <-closing:
				default:
					failed <- fmt.Errorf("wait on rtnetlink socket: %w", err)
				}
				return
			case readErr == unix.ENOBUFS:
				// The socket is still subscribed. A full collection repairs
				// state lost when the receive queue overflowed.
				signalNetworkChange(changed)
			case readErr != nil:
				failed <- fmt.Errorf("receive rtnetlink notification: %w", readErr)
				return
			default:
				if origin, ok := sender.(*unix.SockaddrNetlink); ok && origin.Pid == 0 {
					signalNetworkChange(changed)
				}
			}
		}
	}()
	return networkChanges{changed: changed, failed: failed, stop: func() error {
		close(closing)
		err := socket.Close()
		<-done
		return err
	}}, nil
}
