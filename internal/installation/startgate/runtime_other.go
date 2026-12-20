//go:build !linux

package startgate

// CheckRun performs a short admission check. Only AcquireStart gives
// callers a lease that outlives the check.
func CheckRun() error {
	release, err := AcquireStart()
	if err != nil {
		return err
	}
	release()
	return nil
}
