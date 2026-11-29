package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/release"
)

// inspect/verify are public-material operations. Neither reads stdin, generates
// keys, rewrites signed bytes, invokes installation nor changes product roots.
func publicRun(mode string, args []string, out, stderr io.Writer) int {
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	flags.SetOutput(stderr)
	manifest := flags.String("manifest", "", "exact v2 manifest")
	public := flags.String("public-key", "", "base64 Ed25519 public key file")
	signature := flags.String("signature", "", "raw detached signature (verify only)")
	published := flags.Bool("published", false, "verify the published manifest and signature filenames")
	artifactDir := flags.String("artifacts", "", "check the exact artifacts named in the signed manifest")
	afterVersion := flags.String("after-version", "", "require the signed version to be newer than this version")
	machine := flags.Bool("json", false, "JSON result")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || *manifest == "" || *public == "" || (mode == "verify") != (*signature != "") || ((*published || *artifactDir != "" || *afterVersion != "") && mode != "verify") {
		fmt.Fprintln(stderr, "manifest/public-key and verify signature required")
		return 2
	}
	fail := func(message string) int { fmt.Fprintln(stderr, message); return 1 }
	data, err := readPublicFile(*manifest, release.ReleaseManifestLimit)
	if err != nil {
		return fail("invalid bounded manifest file")
	}
	encoded, err := readPublicFile(*public, 256)
	if err != nil {
		return fail("invalid bounded public key file")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return fail("invalid Ed25519 public key")
	}
	id, err := release.PublisherKeyID(key)
	if err != nil {
		return fail("invalid publisher key identity")
	}
	m, err := release.ValidateReleaseManifest(data)
	if err != nil {
		return fail("invalid release manifest structure")
	}
	if m.KeyID != id {
		return fail("manifest publisher key identity mismatch")
	}
	status, artifactStatus := "not_checked", "not_checked"
	if mode == "verify" {
		sig, err := readPublicFile(*signature, ed25519.SignatureSize)
		if err != nil || len(sig) != ed25519.SignatureSize {
			return fail("invalid detached signature file")
		}
		keys, err := release.NewPublisherKeys([]ed25519.PublicKey{key})
		if err != nil {
			return fail("invalid public key")
		}
		proof, err := keys.Verify(data, sig, m.Version)
		if err != nil {
			return fail("release signature or metadata rejected")
		}
		if *published && !validPublishedNames(proof, filepath.Base(*manifest), filepath.Base(*signature)) {
			return fail("release metadata does not match its published names")
		}
		if *afterVersion != "" {
			previous, err := release.ParseVersion(*afterVersion)
			current, _ := release.ParseVersion(m.Version) // Validated with the manifest.
			if err != nil || current.Compare(previous) <= 0 {
				return fail("release does not advance the previous version")
			}
		}
		if *artifactDir != "" {
			for _, asset := range m.Assets {
				if err := verifyArtifact(filepath.Join(*artifactDir, asset.Name), asset); err != nil {
					return fail("published artifact bytes do not match: " + asset.Name)
				}
			}
			artifactStatus = "passed"
		}
		status = "passed"
	}
	if *machine {
		result := map[string]any{"schemaVersion": 1, "ok": true, "version": m.Version, "buildId": m.BuildID, "keyId": id, "assets": len(m.Assets), "signature": status, "artifactBytes": artifactStatus}
		if json.NewEncoder(out).Encode(result) != nil {
			return fail("unable to write result")
		}
	} else {
		fmt.Fprintf(out, "Release manifest %s; signature %s; artifact bytes %s\n", mode, status, artifactStatus)
	}
	return 0
}

func validPublishedNames(proof release.VerifiedRelease, manifest, signature string) bool {
	for _, pair := range [][2]string{
		{release.ReleaseManifestName, release.ReleaseSignatureName},
		{release.XZReleaseManifestName, release.XZReleaseSignatureName},
		{release.ExtendedReleaseManifestName, release.ExtendedReleaseSignatureName},
		{release.MSIReleaseManifestName, release.MSIReleaseSignatureName},
	} {
		if manifest == pair[0] && signature == pair[1] {
			return proof.ValidateLocation(manifest) == nil
		}
	}
	return false
}

func verifyArtifact(path string, asset release.ReleaseAsset) error {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() != asset.Size {
		return release.ErrMetadata
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !os.SameFile(before, current) || current.Size() != asset.Size {
		return release.ErrMetadata
	}
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, asset.Size+1))
	if err != nil || size != asset.Size || fmt.Sprintf("%x", hash.Sum(nil)) != asset.SHA256 {
		return release.ErrUntrusted
	}
	return nil
}

func readPublicFile(path string, limit int64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > limit {
		return nil, errors.New("invalid public file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(before, current) {
		f.Close()
		return nil, errors.New("public file identity changed")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	err = errors.Join(readErr, f.Close())
	if err != nil || int64(len(data)) > limit {
		return nil, errors.Join(errors.New("public file read failed"), err)
	}
	return data, nil
}
