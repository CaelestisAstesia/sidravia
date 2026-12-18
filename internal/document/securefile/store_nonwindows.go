//go:build !windows

package securefile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const (
	secureTempAttempts    = 16
	secureTempRandomBytes = 16
)

type otherSecureFileOperations struct{}

func init() {
	platformOperationsFactory = func() secureFileOperations { return newOtherSecureFileOperations() }
}

func newOtherSecureFileOperations() *otherSecureFileOperations {
	return &otherSecureFileOperations{}
}

func (*otherSecureFileOperations) resolveOwner(string) (resolvedOwner, error) {
	return resolvedOwner{}, nil
}

func (*otherSecureFileOperations) ensureDirectory(path string, _ resolvedOwner) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return classifyOtherProtection(os.Chmod(path, 0700))
}

func (*otherSecureFileOperations) inspectDestination(path string) (bool, error) {
	information, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if information.Mode()&os.ModeSymlink != 0 || !information.Mode().IsRegular() {
		return false, os.ErrPermission
	}
	return true, nil
}

func (*otherSecureFileOperations) hardenDestination(path string, _ resolvedOwner) error {
	return classifyOtherProtection(os.Chmod(path, 0600))
}

func (*otherSecureFileOperations) openForRead(path string) (io.ReadCloser, error) {
	return os.Open(path)
}

func (*otherSecureFileOperations) createTemp(directory, stem string, _ resolvedOwner) (writableTemp, error) {
	return createOtherTemp(directory, stem, 0600)
}

func (*otherSecureFileOperations) ensureUnprotectedDirectory(path string) error {
	return os.MkdirAll(path, 0700)
}

func (*otherSecureFileOperations) createUnprotectedTemp(directory, stem string) (writableTemp, error) {
	return createOtherTemp(directory, stem, 0600)
}

func createOtherTemp(directory, stem string, mode os.FileMode) (writableTemp, error) {
	for attempt := 0; attempt < secureTempAttempts; attempt++ {
		random := make([]byte, secureTempRandomBytes)
		if _, err := io.ReadFull(rand.Reader, random); err != nil {
			return nil, err
		}
		path := filepath.Join(directory, secureTempBasename(stem, random))
		if !validDirectChild(directory, path) {
			return nil, os.ErrInvalid
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return file, nil
	}
	return nil, os.ErrExist
}

func classifyOtherProtection(err error) error {
	if errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) {
		return errors.Join(ProtectionUnsupported, err)
	}
	return err
}

func secureTempBasename(stem string, random []byte) string {
	return "." + stem + "." + hex.EncodeToString(random) + ".tmp"
}

// commit preserves the distinction between replacing an inspected file and
// creating a new destination. A new file must not overwrite a destination that
// appeared since inspection, particularly a directly restorable recovery copy.
func (*otherSecureFileOperations) commit(tempPath, destinationPath string, destinationExists bool) (bool, error) {
	var removeErr error
	if destinationExists {
		if err := os.Rename(tempPath, destinationPath); err != nil {
			return false, err
		}
	} else {
		committed, err := commitNewFile(tempPath, destinationPath)
		if !committed {
			return false, err
		}
		removeErr = err
	}

	directory, err := os.Open(filepath.Dir(destinationPath))
	if err != nil {
		return true, errors.Join(removeErr, err)
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	return true, errors.Join(removeErr, syncErr, closeErr)
}

func (*otherSecureFileOperations) removeTemp(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func checkPlainComponent(string) error { return nil }
