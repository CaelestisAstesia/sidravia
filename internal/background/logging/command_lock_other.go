//go:build !linux && !darwin && !windows

package logging

import "errors"

func lockCommandFile(string) (func(), error) {
	return nil, errors.New("command log locking is unsupported")
}
