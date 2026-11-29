package configstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"sidravia/internal/daemon/internal/application/internal/configstore/credentialstore"
)

var ErrCredentialCleanupPending = errors.New("credential cleanup pending")

const maxUncertainCredentialWrites = 32

// A reservation is durable before Put. If the writer disappears while its
// outcome is uncertain, a single negative lookup cannot prove a late put
// will not finish. Retired, previously committed entries have no such race.
type credentialCleanup struct {
	Reference      credentialstore.Reference `json:"reference"`
	WriteUncertain bool                      `json:"writeUncertain,omitempty"`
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
