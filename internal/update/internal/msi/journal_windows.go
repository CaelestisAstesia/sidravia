//go:build windows

// The journal records an update across the installer and application process
// lifetimes. Receipt I/O has its own mutex so status reads and recovery writes
// cannot hold the installation startup gate while a new process checks it.
package msi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/maintenance"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
	msiinstall "sidravia/internal/installation/msi"
	"sidravia/internal/installation/winmutex"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
	packagefiles "sidravia/internal/release/files"
)

const msiOutcomeName = "msi-outcome.json"
const msiReceiptLimit = 2*release.ReleaseManifestLimit + 1024*1024

type msiTransaction struct {
	OwnerSID                         string              `json:"ownerSid"`
	Token                            string              `json:"token"`
	Archive                          string              `json:"archive"`
	Baseline                         []packagefiles.File `json:"baseline"`
	Old, Target                      msiinstall.Product
	OldGeneration                    string            `json:"oldGeneration,omitempty"`
	Candidate                        release.Candidate `json:"candidate"`
	Manifest, Signature              []byte
	Desktop                          bool       `json:"desktop"`
	Outcome                          msiOutcome `json:"outcome"`
	RestartMode, LogLevel, Namespace string
	Before                           daemonctl.Identity  `json:"before"`
	RecoveryIntent                   *maintenance.Intent `json:"recoveryIntent,omitempty"`
}

func msiRecordPath() (string, error) {
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return "", err
	}
	if err := securefile.EnsurePlainDirectory(filepath.Join(base, "msi")); err != nil {
		return "", err
	}
	old := filepath.Join(base, msiOutcomeName)
	return layout.MaintenanceRecord(filepath.Join(base, "msi", "outcome.json"), old)
}

func lockMSIReceipt(ctx context.Context) (func(), error) {
	wait, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	retry := time.NewTicker(20 * time.Millisecond)
	defer retry.Stop()
	for {
		if err := wait.Err(); err != nil {
			return nil, err
		}
		unlock, err := winmutex.AcquireMSIReceipt()
		if !errors.Is(err, winmutex.ErrInstallationBusy) {
			return unlock, err
		}
		select {
		case <-retry.C:
		case <-wait.Done():
			return nil, wait.Err()
		}
	}
}

func loadMSITransaction(ctx context.Context) (msiTransaction, bool, error) {
	var tx msiTransaction
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return tx, false, err
	}
	unlock, err := lockMSIReceipt(ctx)
	if err != nil {
		return tx, false, err
	}
	defer unlock()
	path, err := msiRecordPath()
	if err != nil {
		return tx, false, err
	}
	data, exists, err := store.Read(ctx, path, msiReceiptLimit)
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
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	data, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	if len(data) > msiReceiptLimit {
		return release.ErrMetadata
	}
	unlock, err := lockMSIReceipt(context.Background())
	if err != nil {
		return err
	}
	defer unlock()
	path, err := msiRecordPath()
	if err != nil {
		return err
	}
	if filepath.Base(path) == msiOutcomeName {
		// Move the validated historical record atomically before committing the next state.
		next := filepath.Join(filepath.Dir(path), "msi", "outcome.json")
		if err := securefile.EnsurePlainDirectory(filepath.Dir(next)); err != nil {
			return err
		}
		if err := os.Rename(path, next); err != nil {
			return err
		}
		path = next
	}
	return store.Replace(context.Background(), path, data)
}

// Store the signed input with the transaction. Candidate-cache eviction is
// independent of recovery of a previously committed installation.
func (tx *msiTransaction) preserveMSI(archive *os.File) (retErr error) {
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return err
	}
	root := filepath.Join(base, "msi", "recovery")
	if err := securefile.EnsurePlainDirectory(root); err != nil {
		return err
	}
	directory := filepath.Join(root, tx.Token)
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
	if parent != "msi-proof-"+tx.Token && parent != filepath.Join("msi", "recovery", tx.Token) {
		return "", release.ErrMetadata
	}
	return filepath.Join(base, relative), nil
}

func (tx msiTransaction) saveResult() error {
	if err := tx.save(); err != nil {
		return err
	}
	if !tx.Outcome.InstallationReplaced &&
		((tx.Outcome.State != msiCompleted && tx.Outcome.State != msiNotCommitted) || tx.Outcome.needsReboot()) {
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
