package configstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/document"
)

type StorageMode string

const (
	StorageKeyring   StorageMode = "keyring"
	StoragePlaintext StorageMode = "plaintext"
)

func (catalog *Catalog) CredentialStorage(ctx context.Context, id connectionconfig.ID) (StorageMode, error) {
	if !id.Valid() {
		return "", catalogInvalidArgument(nil)
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return "", err
	}
	record, ok := catalog.records[id]
	if !ok {
		return "", document.NewFailure(document.FailureNotFound, nil)
	}
	if catalog.backend == nil {
		return "", nil
	}
	if record.reference != "" {
		return StorageKeyring, nil
	}
	return StoragePlaintext, nil
}

// Portable copies share the serialized reference, never the wallet item.
// The path identifies a storage scope, not an access-control boundary.
func (catalog *Catalog) walletReference(ref credentialstore.Reference) credentialstore.Reference {
	if catalog.walletScope == "" {
		return ref
	}
	digest := sha256.Sum256([]byte("sidravia-portable\x00" + catalog.path + "\x00" + string(ref)))
	return credentialstore.Reference(hex.EncodeToString(digest[:16]))
}

// credentialReference snapshots an owned reference without holding the catalog
// lock while a wallet event or explicit unlock interaction is pending.
func (catalog *Catalog) credentialReference(ctx context.Context, id connectionconfig.ID, expectedVersion string) (credentialstore.Reference, error) {
	if !id.Valid() {
		return "", catalogInvalidArgument(nil)
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return "", err
	}
	record, ok := catalog.records[id]
	if expectedVersion != "" && (!ok || record.version != expectedVersion) {
		return "", ErrVersionConflict
	}
	if !ok {
		return "", document.NewFailure(document.FailureNotFound, nil)
	}
	if record.reference == "" {
		return "", credentialstore.CodeUnsupported
	}
	return record.reference, nil
}

func (catalog *Catalog) WaitCredentialChange(ctx context.Context, id connectionconfig.ID, expectedVersion string) error {
	ref, err := catalog.credentialReference(ctx, id, expectedVersion)
	if err != nil {
		return err
	}
	watcher, ok := catalog.backend.(credentialstore.ChangeWatcher)
	if !ok {
		return credentialstore.CodeUnsupported
	}
	if err := watcher.WaitForChange(ctx, catalog.walletReference(ref)); err != nil || expectedVersion == "" {
		return knownCredentialStatus(err)
	}
	_, err = catalog.credentialReference(ctx, id, expectedVersion)
	return err
}

// saveCredential requires catalog.mu while staging, replacing, and retiring a
// credential. Active records never refer to an item that has not been written.
func (catalog *Catalog) saveCredential(ctx context.Context, candidate map[connectionconfig.ID]catalogRecord, id connectionconfig.ID, password string, allowUnprotected bool, mode StorageMode, ordinary *OrdinaryAutomation) error {
	if mode != "" && mode != StorageKeyring && mode != StoragePlaintext {
		return catalogInvalidArgument(nil)
	}
	if catalog.keyringOnly && mode == StoragePlaintext {
		return credentialstore.CodeUnsupported
	}
	if catalog.backend == nil {
		if mode == StorageKeyring {
			return credentialstore.CodeUnsupported
		}
		record := candidate[id]
		record.password = password
		candidate[id] = record
		return catalog.commitCatalog(ctx, candidate, catalog.credentialCleanup, allowUnprotected, ordinary)
	}

	if catalog.walletScope != "" && mode == "" {
		mode = StoragePlaintext
		if catalog.records[id].reference != "" {
			mode = StorageKeyring
		}
	}
	if mode != StoragePlaintext && catalog.uncertainCredentialWrites() >= maxUncertainCredentialWrites {
		recoveryErr := catalog.recoverCredentials(ctx)
		if catalog.uncertainCredentialWrites() >= maxUncertainCredentialWrites {
			return errors.Join(credentialstore.CodeUnavailable, ErrCredentialCleanupPending, recoveryErr)
		}
	}
	cleanup := catalog.credentialCleanup
	record := candidate[id]
	noProvider := false
	record.password = password
	record.reference = ""
	if mode != StoragePlaintext {
		if len(password) > credentialstore.MaxSecretBytes {
			return credentialstore.CodeInvalidRequest
		}
		ref, err := catalog.nextCredentialReference()
		if err != nil {
			return err
		}
		reserved := catalog.appendCredentialCleanup(cleanup, ref, true)
		if err := catalog.commitCatalog(ctx, catalog.records, reserved, false); err != nil {
			return err
		}
		secret := []byte(password)
		putErr := catalog.backend.Put(ctx, catalog.walletReference(ref), secret)
		clear(secret)
		switch {
		case putErr == nil:
			record.password = ""
			record.reference = ref
		case errors.Is(putErr, credentialstore.CodeNoProvider):
			// Existing references are evidence that this environment
			// depends on a keyring, even when its provider is absent now.
			if catalog.walletScope != "" || catalog.keyringOnly || catalog.hasKeyringReferences() {
				return errors.Join(credentialstore.CodeUnavailable, catalog.discardCredentialReservation(ctx, cleanup))
			}
			// A healthy environment with no provider allows protected
			// plaintext. No backend mutation was attempted.
			noProvider = true
		case errors.Is(putErr, credentialstore.ErrOperationNotStarted),
			errors.Is(putErr, credentialstore.CodeLocked),
			errors.Is(putErr, credentialstore.CodeInsecureTransport),
			errors.Is(putErr, credentialstore.CodeInvalidRequest),
			errors.Is(putErr, credentialstore.CodeUnsupported):
			return errors.Join(putErr, catalog.discardCredentialReservation(ctx, cleanup))
		default:
			// Cancellation or a transport failure may race a completed
			// Put. Preserve the existing record and recover the reservation.
			return putErr
		}
	}

	candidate[id] = record
	retired := catalog.appendCredentialCleanup(cleanup, catalog.records[id].reference, false)
	if err := catalog.commitCatalog(ctx, candidate, retired, false, ordinary); err != nil {
		if noProvider {
			return errors.Join(err, catalog.discardCredentialReservation(ctx, cleanup))
		}
		return err
	}
	catalog.tryCredentialCleanup(ctx)
	return nil
}

// A known-undispatched Put leaves only internal journal housekeeping. Give
// that rollback its own short context even if the request was canceled.
func (catalog *Catalog) discardCredentialReservation(ctx context.Context, cleanup []credentialCleanup) error {
	recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	return catalog.commitCatalog(recoveryCtx, catalog.records, cleanup, false)
}

func knownCredentialStatus(err error) error {
	if errors.Is(err, credentialstore.CodeNoProvider) {
		return credentialstore.CodeUnavailable
	}
	return err
}

func (catalog *Catalog) hasKeyringReferences() bool {
	for _, record := range catalog.records {
		if record.reference != "" {
			return true
		}
	}
	return false
}

func (catalog *Catalog) nextCredentialReference() (credentialstore.Reference, error) {
	for range 8 {
		generated, err := newConfigurationVersion()
		if err != nil {
			return "", err
		}
		ref := credentialstore.Reference(generated)
		if slices.ContainsFunc(catalog.credentialCleanup, func(entry credentialCleanup) bool {
			return entry.Reference == ref
		}) {
			continue
		}
		var collision bool
		for _, record := range catalog.records {
			if record.reference == ref {
				collision = true
				break
			}
		}
		if !collision {
			return ref, nil
		}
	}
	return "", document.NewFailure(document.FailureConflict, nil)
}
