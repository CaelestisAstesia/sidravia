package configstore

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/daemon/internal/application/internal/configstore/credentialstore"
	"sidravia/internal/document"
)

var ErrCredentialCleanupPending = errors.New("credential cleanup pending")

type StorageMode string

const maxUncertainCredentialWrites = 32

const (
	StorageKeyring   StorageMode = "keyring"
	StoragePlaintext StorageMode = "plaintext"
)

// A reservation is durable before Put. If the writer disappears while its
// outcome is uncertain, a single negative lookup cannot prove a late put
// will not finish. Retired, previously committed entries have no such race.
type credentialCleanup struct {
	Reference      credentialstore.Reference `json:"reference"`
	WriteUncertain bool                      `json:"writeUncertain,omitempty"`
}

func (entry *credentialCleanup) UnmarshalJSON(data []byte) error {
	var wire struct {
		Reference      credentialstore.Reference `json:"reference"`
		WriteUncertain json.RawMessage           `json:"writeUncertain"`
	}
	if err := decodeCatalogObject(data, &wire, []string{"reference", "writeUncertain"}); err != nil {
		return err
	}
	if !wire.Reference.Valid() {
		return document.NewFailure(document.FailureInvalidDocument, nil)
	}
	var uncertain *bool
	if len(wire.WriteUncertain) > 0 {
		if err := json.Unmarshal(wire.WriteUncertain, &uncertain); err != nil || uncertain == nil {
			return document.NewFailure(document.FailureInvalidDocument, nil)
		}
	}
	*entry = credentialCleanup{Reference: wire.Reference, WriteUncertain: uncertain != nil && *uncertain}
	return nil
}

func validCredentialReferences(records map[connectionconfig.ID]catalogRecord, cleanup []credentialCleanup) bool {
	seen := make(map[credentialstore.Reference]bool, len(records)+len(cleanup))
	for _, record := range records {
		if record.reference == "" {
			continue
		}
		if !record.reference.Valid() || record.password != "" || seen[record.reference] {
			return false
		}
		seen[record.reference] = true
	}
	for _, pending := range cleanup {
		if !pending.Reference.Valid() || seen[pending.Reference] {
			return false
		}
		seen[pending.Reference] = true
	}
	return true
}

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

func (catalog *Catalog) UnlockCredential(ctx context.Context, id connectionconfig.ID) error {
	ref, err := catalog.credentialReference(ctx, id, "")
	if err != nil {
		return err
	}
	return knownCredentialStatus(catalog.backend.Unlock(ctx, ref))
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
	if err := watcher.WaitForChange(ctx, ref); err != nil || expectedVersion == "" {
		return knownCredentialStatus(err)
	}
	_, err = catalog.credentialReference(ctx, id, expectedVersion)
	return err
}

// saveCredential requires catalog.mu while staging, replacing, and retiring a
// credential. Active records never refer to an item that has not been written.
func (catalog *Catalog) saveCredential(ctx context.Context, candidate map[connectionconfig.ID]catalogRecord, id connectionconfig.ID, password string, allowUnprotected bool, mode StorageMode) error {
	if mode != "" && mode != StorageKeyring && mode != StoragePlaintext {
		return catalogInvalidArgument(nil)
	}
	if catalog.backend == nil {
		if mode == StorageKeyring {
			return credentialstore.CodeUnsupported
		}
		record := candidate[id]
		record.password = password
		candidate[id] = record
		return catalog.commit(ctx, candidate, allowUnprotected)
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
		reserved := appendCredentialCleanup(cleanup, ref, true)
		if err := catalog.commitCatalog(ctx, catalog.records, reserved, false); err != nil {
			return err
		}
		secret := []byte(password)
		putErr := catalog.backend.Put(ctx, ref, secret)
		clear(secret)
		switch {
		case putErr == nil:
			record.password = ""
			record.reference = ref
		case errors.Is(putErr, credentialstore.CodeNoProvider):
			// Existing references are evidence that this environment
			// depends on a keyring, even when its provider is absent now.
			if catalog.hasKeyringReferences() {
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
	retired := appendCredentialCleanup(cleanup, catalog.records[id].reference, false)
	if err := catalog.commitCatalog(ctx, candidate, retired, false); err != nil {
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

func (catalog *Catalog) uncertainCredentialWrites() int {
	total := 0
	for _, entry := range catalog.credentialCleanup {
		if entry.WriteUncertain {
			total++
		}
	}
	return total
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

func appendCredentialCleanup(cleanup []credentialCleanup, ref credentialstore.Reference, writeUncertain bool) []credentialCleanup {
	if ref == "" {
		return cleanup
	}
	return append(slices.Clone(cleanup), credentialCleanup{Reference: ref, WriteUncertain: writeUncertain})
}

// CredentialCleanupWake coalesces notifications of durable cleanup work.
func (catalog *Catalog) CredentialCleanupWake() <-chan struct{} {
	return catalog.cleanupWake
}

func (catalog *Catalog) signalCredentialCleanup() {
	if len(catalog.credentialCleanup) != 0 {
		select {
		case catalog.cleanupWake <- struct{}{}:
		default:
		}
	}
}

func (catalog *Catalog) WaitForCredentialCleanupChange(ctx context.Context) error {
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	catalog.mu.Lock()
	var ref credentialstore.Reference
	if len(catalog.credentialCleanup) != 0 {
		ref = catalog.credentialCleanup[0].Reference
	}
	catalog.mu.Unlock()
	watcher, ok := catalog.backend.(credentialstore.ChangeWatcher)
	if !ok || ref == "" {
		return credentialstore.CodeUnsupported
	}
	return knownCredentialStatus(watcher.WaitForChange(ctx, ref))
}

func (catalog *Catalog) RecoverCredentials(ctx context.Context) error {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	err := catalog.recoverCredentials(ctx)
	if len(catalog.credentialCleanup) != 0 {
		return errors.Join(err, ErrCredentialCleanupPending)
	}
	return err
}

func (catalog *Catalog) tryCredentialCleanup(ctx context.Context) {
	// A cleanup failure cannot undo a published catalog edit. Unresolved
	// references stay durable and RecoverCredentials can retry or report them.
	_ = catalog.recoverCredentials(ctx)
}

// Use a small rotating batch so uncertain reservations and slow providers
// cannot monopolize catalog operations or starve the other pending entries.
func (catalog *Catalog) recoverCredentials(ctx context.Context) error {
	if catalog.backend == nil || len(catalog.credentialCleanup) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	current := catalog.credentialCleanup
	done := make(map[credentialstore.Reference]bool)
	var outcome error
	for range min(len(current), 4) {
		if ctx.Err() != nil {
			outcome = errors.Join(outcome, ctx.Err())
			break
		}
		index := catalog.cleanupCursor % len(current)
		entry := current[index]
		catalog.cleanupCursor = index + 1
		err := knownCredentialStatus(catalog.backend.Delete(ctx, entry.Reference))
		switch {
		case err == nil || !entry.WriteUncertain && errors.Is(err, credentialstore.CodeMissing):
			done[entry.Reference] = true
		case errors.Is(err, credentialstore.CodeMissing):
			// The original write may still finish. A subsequent successful
			// Delete (rather than a missing item) settles this reservation.
		default:
			outcome = errors.Join(outcome, err)
		}
	}
	if len(done) == 0 {
		return outcome
	}
	remaining := make([]credentialCleanup, 0, len(current)-len(done))
	for _, entry := range current {
		if !done[entry.Reference] {
			remaining = append(remaining, entry)
		}
	}
	// Preserve observed deletions independently of a later operation's
	// deadline. In particular, a disappeared uncertain item is otherwise
	// indistinguishable from a late Put that has not reached the wallet.
	commitCtx, commitCancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer commitCancel()
	return errors.Join(outcome, catalog.commitCatalog(commitCtx, catalog.records, remaining, false))
}
