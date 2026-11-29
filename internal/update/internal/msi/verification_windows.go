//go:build windows

package msi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"

	"sidravia/internal/installation/layout"
	"sidravia/internal/process/winproc"
	"sidravia/internal/release"
	packagefiles "sidravia/internal/release/files"
)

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
