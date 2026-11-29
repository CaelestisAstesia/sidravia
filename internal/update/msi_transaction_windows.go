//go:build windows

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/launch"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
	packagefiles "sidravia/internal/release/files"
)

const (
	msiAwaitingResult = "pending"
	msiNotCommitted   = "not_committed"
	msiCleanupPending = "cleanup_pending"
	msiCompleted      = "completed"
	msiUnconfirmed    = "unconfirmed"
)

type msiTransaction struct {
	OwnerSID                         string              `json:"ownerSid"`
	Token                            string              `json:"token"`
	Archive                          string              `json:"archive"`
	Baseline                         []packagefiles.File `json:"baseline"`
	Old, Target                      msiProduct
	Candidate                        release.Candidate `json:"candidate"`
	Manifest, Signature              []byte
	Desktop                          bool       `json:"desktop"`
	Outcome                          msiOutcome `json:"outcome"`
	RestartMode, LogLevel, Namespace string
	Before                           daemonctl.Identity `json:"before"`
}

func msiRecordPath() (string, error) {
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, msiOutcomeName), nil
}

func loadMSITransaction(ctx context.Context) (msiTransaction, bool, error) {
	var tx msiTransaction
	path, err := msiRecordPath()
	if err != nil {
		return tx, false, err
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return tx, false, err
	}
	data, exists, err := store.Read(ctx, path, 2*release.ReleaseManifestLimit+8192)
	if err != nil || !exists {
		return tx, exists, err
	}
	err = jsondoc.DecodeStrict(data, &tx)
	if err == nil {
		_, err = tx.verify()
	}
	return tx, true, err
}

func (tx msiTransaction) save() error {
	path, err := msiRecordPath()
	if err != nil {
		return err
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	data, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	return store.Replace(context.Background(), path, data)
}

func (tx msiTransaction) verify() (release.VerifiedRelease, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return release.VerifiedRelease{}, err
	}
	token, tokenErr := hex.DecodeString(tx.Token)
	if tokenErr != nil || len(token) != 16 || hex.EncodeToString(token) != tx.Token {
		return release.VerifiedRelease{}, release.ErrMetadata
	}
	oldVersion, _ := msiVersion(tx.Old.Version)
	targetVersion, _ := msiVersion(tx.Target.Version)
	ns, err := layout.NewNamespace(tx.Namespace)
	if err != nil || ns.String() != tx.Namespace || (tx.RestartMode != "" && tx.RestartMode != "desktop" && tx.RestartMode != "headless") {
		return release.VerifiedRelease{}, release.ErrMetadata
	}
	if tx.OwnerSID != user.User.Sid.String() || !tx.Old.valid() || !tx.Target.valid() ||
		tx.Old.Code == tx.Target.Code || targetVersion <= oldVersion || tx.Outcome.TargetVersion != tx.Candidate.Version {
		return release.VerifiedRelease{}, release.ErrMetadata
	}
	proof, err := release.PublisherTrust().Verify(tx.Manifest, tx.Signature, tx.Candidate.Version)
	if err != nil {
		return proof, err
	}
	asset, err := proof.Asset(tx.Candidate)
	if err != nil || asset.Kind != release.MSIGUIInstaller || asset.OS != "windows" || asset.Arch != runtime.GOARCH {
		return proof, release.ErrUntrusted
	}
	return proof, nil
}

// registrations also checks each exact code separately: an entry missing
// from the UpgradeCode index is not proof that its ProductCode was removed.
func (tx msiTransaction) registrations(directory string) (old, target bool, err error) {
	installed, err := msiInventory(directory)
	if err != nil {
		return false, false, err
	}
	for _, product := range []msiProduct{tx.Old, tx.Target} {
		exact, present, err := msiRegistration(product.Code, directory)
		if err != nil {
			return false, false, err
		}
		if present {
			if exact != product || installed[product.Code] != product {
				return false, false, release.ErrMetadata
			}
			delete(installed, product.Code)
		}
		if product == tx.Old {
			old = present
		} else {
			target = present
		}
	}
	if len(installed) != 0 {
		return false, false, release.ErrMetadata
	}
	return old, target, nil
}

func (tx msiTransaction) targetFiles(directory string, proof release.VerifiedRelease) error {
	desktop, err := msiHasDesktop(tx.Target)
	if err != nil || desktop != tx.Desktop {
		return errors.Join(release.ErrMetadata, err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	index, err := root.Open(packagefiles.Name)
	if err != nil {
		return err
	}
	contents, readErr := io.ReadAll(io.LimitReader(index, packagefiles.SizeLimit+1))
	if err := errors.Join(readErr, index.Close()); err != nil {
		return err
	}
	inventory, err := proof.VerifyFiles(tx.Candidate, contents)
	if err != nil {
		return err
	}
	return verifyMSILaunchFiles(directory, desktop, inventory.Files)
}

func msiLaunchFiles(desktop bool) map[string]bool {
	files := map[string]bool{"sidraviactl.exe": true, "sidraviad.exe": true, "sidraviaupdater.exe": true}
	if desktop {
		files["Sidravia.exe"] = true
	}
	return files
}

func snapshotMSILaunchFiles(directory string, desktop bool) ([]packagefiles.File, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var files []packagefiles.File
	for name := range msiLaunchFiles(desktop) {
		if err := winproc.CheckPlainPath(filepath.Join(directory, name)); err != nil {
			return nil, err
		}
		file, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		size, readErr := io.Copy(hash, file)
		if err := errors.Join(readErr, file.Close()); err != nil {
			return nil, err
		}
		files = append(files, packagefiles.File{Path: name, Size: size, SHA256: hex.EncodeToString(hash.Sum(nil))})
	}
	return files, nil
}

func verifyMSILaunchFiles(directory string, desktop bool, files []packagefiles.File) error {
	required := msiLaunchFiles(desktop)
	for _, file := range files {
		if required[file.Path] {
			pin, err := winproc.PinExecutable(filepath.Join(directory, file.Path), file.Size, file.SHA256)
			if err != nil {
				return err
			}
			if err := pin.Close(); err != nil {
				return err
			}
			delete(required, file.Path)
		}
	}
	if len(required) != 0 {
		return release.ErrMetadata
	}
	return nil
}

// Store the signed input with the transaction. Candidate-cache eviction is
// independent of recovery of a previously committed installation.
func (tx *msiTransaction) preserveMSI(archive *os.File) (retErr error) {
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return err
	}
	directory := filepath.Join(base, "msi-proof-"+tx.Token)
	if err := os.Mkdir(directory, 0700); err != nil {
		return err
	}
	tx.Archive = filepath.Join(directory, tx.Candidate.Name)
	defer func() {
		if retErr != nil {
			_ = os.Remove(tx.Archive)
			_ = os.Remove(directory)
		}
	}()
	target, err := os.OpenFile(tx.Archive, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	size, copyErr := io.Copy(target, io.NewSectionReader(archive, 0, tx.Candidate.Size))
	if err := errors.Join(copyErr, target.Sync(), target.Close()); err != nil {
		return err
	}
	if size != tx.Candidate.Size {
		return release.ErrUntrusted
	}
	return tx.save()
}

func (tx msiTransaction) proofArchive(base string) (string, error) {
	relative, err := filepath.Rel(base, tx.Archive)
	if err != nil || !filepath.IsLocal(relative) || filepath.Base(relative) != tx.Candidate.Name {
		return "", release.ErrMetadata
	}
	parent := filepath.Dir(relative)
	if parent != "msi-proof-"+tx.Token {
		return "", release.ErrMetadata
	}
	return filepath.Join(base, relative), nil
}

func (tx msiTransaction) saveResult() error {
	if err := tx.save(); err != nil {
		return err
	}
	if (tx.Outcome.State != msiCompleted && tx.Outcome.State != msiNotCommitted) || tx.Outcome.needsReboot() {
		return nil
	}
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return err
	}
	file, err := tx.proofArchive(base)
	if err != nil {
		return err
	}
	if err := winproc.CheckPlainPath(filepath.Dir(file)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(filepath.Dir(file))
}

func (tx msiTransaction) state(directory string, proof release.VerifiedRelease) (string, error) {
	old, target, err := tx.registrations(directory)
	if err != nil || (!old && !target) {
		return msiUnconfirmed, errors.Join(release.ErrMetadata, err)
	}
	if !target {
		desktop, err := msiHasDesktop(tx.Old)
		if err != nil || desktop != tx.Desktop {
			return msiUnconfirmed, errors.Join(release.ErrMetadata, err)
		}
		if err := verifyMSILaunchFiles(directory, desktop, tx.Baseline); err != nil {
			return msiUnconfirmed, err
		}
		return msiNotCommitted, nil
	}
	if err := tx.targetFiles(directory, proof); err != nil {
		return msiUnconfirmed, err
	}
	if old {
		return msiCleanupPending, nil
	}
	return msiCompleted, nil
}

func runInstaller(operation, target, log string) (int, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return -1, err
	}
	args := []string{operation, target, "/qn", "/norestart"}
	if log != "" {
		args = append(args, "/L*V", log)
	}
	cmd := exec.Command(filepath.Join(system, "msiexec.exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) {
			return status.ExitCode(), fmt.Errorf("Windows Installer returned %d", status.ExitCode())
		}
		return -1, err
	}
	return 0, nil
}

// removeOldMSI only accepts the predecessor of this signed, now installed
// target. A missing predecessor turns a repeated recovery into a no-op.
func (tx *msiTransaction) removeOldMSI(directory string, proof release.VerifiedRelease, log string) error {
	state, err := tx.state(directory, proof)
	tx.Outcome.State = state
	if err != nil || state != msiCleanupPending {
		return err
	}
	code, removeErr := runInstaller("/x", tx.Old.Code, log)
	tx.Outcome.CleanupExitCode = &code
	tx.Outcome.CleanupFinishedAt = time.Now().UTC()
	tx.Outcome.State, err = tx.state(directory, proof)
	if tx.Outcome.State == msiCompleted {
		return nil
	}
	return errors.Join(errors.New("MSI predecessor removal incomplete"), removeErr, err)
}

func reconcileMSI(ctx context.Context, directory string) (msiTransaction, error) {
	releaseGate, err := winmutex.AcquireInstallation()
	if err != nil {
		return msiTransaction{}, err
	}
	defer releaseGate()
	tx, exists, err := loadMSITransaction(ctx)
	if err != nil || !exists {
		return msiTransaction{}, err
	}
	proof, err := tx.verify()
	if err != nil {
		return msiTransaction{}, err
	}
	if tx.Outcome.needsReboot() {
		return tx, errors.New("restart required before MSI recovery")
	}
	state, err := tx.state(directory, proof)
	if err == nil && state == msiCleanupPending {
		logRoot, logErr := layout.UpdateCacheRoot()
		if logErr != nil {
			return tx, logErr
		}
		archive, pathErr := tx.proofArchive(logRoot)
		if pathErr != nil {
			return tx, pathErr
		}
		pin, pinErr := winproc.PinExecutable(archive, tx.Candidate.Size, tx.Candidate.SHA256)
		if pinErr != nil {
			return tx, pinErr
		}
		signedTarget, packageErr := readMSIPackage(archive)
		if packageErr != nil || signedTarget != tx.Target {
			return tx, errors.Join(release.ErrUntrusted, packageErr, pin.Close())
		}
		evidence, logErr := os.MkdirTemp(logRoot, "msi-recovery-")
		if logErr != nil {
			return tx, errors.Join(logErr, pin.Close())
		}
		err = errors.Join(tx.removeOldMSI(directory, proof, filepath.Join(evidence, "cleanup.log")), pin.Close())
	} else {
		tx.Outcome.State = state
	}
	return tx, errors.Join(err, tx.saveResult())
}

func (out msiOutcome) needsReboot() bool {
	boot := time.Now().Add(-windows.DurationSinceBoot())
	isPending := func(code int, finished time.Time) bool {
		return (code == 3010 || code == 1641) && (finished.IsZero() || !boot.After(finished))
	}
	return isPending(out.ExitCode, out.FinishedAt) ||
		(out.CleanupExitCode != nil && isPending(*out.CleanupExitCode, out.CleanupFinishedAt))
}

func clearPriorMSIProof(directory string) error {
	tx, exists, err := loadMSITransaction(context.Background())
	if !exists || err != nil {
		return err
	}
	proof, err := tx.verify()
	if err != nil {
		return err
	}
	if tx.Outcome.needsReboot() {
		return errors.New("restart required before updating Sidravia")
	}
	state, err := tx.state(directory, proof)
	if err == nil && (state == msiCompleted || state == msiNotCommitted) {
		tx.Outcome.State = state
		return tx.saveResult()
	}
	// A new installation after normal uninstall can have a different
	// ProductCode at the same root. A terminal receipt may retire only its
	// proof file once both of its original registrations are absent.
	if tx.Outcome.State == msiCompleted || tx.Outcome.State == msiNotCommitted {
		_, old, oldErr := msiRegistration(tx.Old.Code, directory)
		_, target, targetErr := msiRegistration(tx.Target.Code, directory)
		if oldErr == nil && targetErr == nil && !old && !target {
			return tx.saveResult()
		}
	}
	return errors.Join(errors.New("previous MSI transaction needs recovery"), err)
}

func (tx *msiTransaction) resume(directory string) error {
	if tx.RestartMode == "" {
		tx.Outcome.Recovery = "not_requested"
		return nil
	}
	proof, err := tx.verify()
	if err != nil {
		return err
	}
	identity := tx.Before
	if tx.Outcome.State != msiNotCommitted {
		identity = daemonctl.Identity{ProductVersion: tx.Candidate.Version, BuildID: proof.BuildID()}
	}
	ns, err := layout.NewNamespace(tx.Namespace)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	probe, err := daemonctl.ProbeApplication(ctx, identity, ns)
	cancel()
	if err != nil {
		return err
	}
	if probe.State == daemonctl.ProbeReachable && probe.Status != nil && probe.Status.Mode == tx.RestartMode {
		tx.Outcome.Recovery = "confirmed"
		return nil
	}
	if probe.State != daemonctl.ProbeStopped && probe.State != daemonctl.ProbeUnreachable {
		return errors.New("background mode or generation changed before MSI recovery")
	}
	return restartMSI(msiOperation{Installation: directory, RestartMode: tx.RestartMode, LogLevel: tx.LogLevel}, &tx.Outcome)
}

func recoverMSI(ctx context.Context, directory string) (any, error) {
	unlock, err := winmutex.AcquireMSIUpdate()
	if err != nil {
		return nil, err
	}
	defer unlock()
	tx, reconcileErr := reconcileMSI(ctx, directory)
	if tx.Outcome.State == "" {
		return nil, reconcileErr
	}
	if tx.Outcome.State == msiUnconfirmed || tx.Outcome.needsReboot() ||
		tx.Outcome.Recovery == "confirmed" || tx.Outcome.Recovery == "not_requested" ||
		tx.Namespace != os.Getenv(launch.EnvNamespace) {
		return tx.Outcome, reconcileErr
	}
	restartErr := tx.resume(directory)
	return tx.Outcome, errors.Join(reconcileErr, restartErr, saveMSIRecovery(tx))
}
