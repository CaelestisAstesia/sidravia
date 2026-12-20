package configstore

import (
	"context"
	"errors"
	"slices"
	"time"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore/credentialstore"
)

var ErrCredentialCleanupPending = errors.New("credential cleanup pending")

const maxUncertainCredentialWrites = 32

// A reservation is durable before Put. If the writer disappears while its
// outcome is uncertain, a single negative lookup cannot prove a late put
// will not finish. Retired, previously committed entries have no such race.
type credentialCleanup struct {
	Scope          string                    `json:"portableScope,omitempty"`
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

func (catalog *Catalog) appendCredentialCleanup(cleanup []credentialCleanup, ref credentialstore.Reference, writeUncertain bool) []credentialCleanup {
	if ref == "" {
		return cleanup
	}
	return append(slices.Clone(cleanup), credentialCleanup{Scope: catalog.walletScope, Reference: ref, WriteUncertain: writeUncertain})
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
	return knownCredentialStatus(watcher.WaitForChange(ctx, catalog.walletReference(ref)))
}

func (catalog *Catalog) RecoverCredentials(ctx context.Context) error {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	return catalog.credentialCleanupResult(catalog.recoverCredentials(ctx))
}

// ClearConfigurations empties the catalogs before draining their cleanup queues.
// Callers must have exclusive access to all catalog files in the cleanup scope.
func ClearConfigurations(ctx context.Context, catalogs ...*Catalog) error {
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	// A migration copy can share an active or pending reference with its
	// source. The last catalog containing it owns its retirement. An earlier
	// catalog must lose its copy of the reference in the same commit that
	// clears its records, so its normal daemon recovery cannot delete a
	// credential that the later catalog still needs after an interrupted clear.
	owners := make(map[credentialstore.Reference]*Catalog)
	for _, catalog := range catalogs {
		catalog.mu.Lock()
		if catalog.backend == nil {
			catalog.mu.Unlock()
			return credentialstore.CodeUnsupported
		}
		for _, record := range catalog.records {
			if record.reference != "" {
				owners[record.reference] = catalog
			}
		}
		for _, entry := range catalog.credentialCleanup {
			owners[entry.Reference] = catalog
		}
		catalog.mu.Unlock()
	}
	for _, catalog := range catalogs {
		if err := catalog.commitClear(ctx, owners); err != nil {
			return err
		}
	}
	for _, catalog := range catalogs {
		if err := catalog.drainCredentialCleanup(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (catalog *Catalog) commitClear(ctx context.Context, owners map[credentialstore.Reference]*Catalog) error {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	pending := slices.DeleteFunc(slices.Clone(catalog.credentialCleanup), func(entry credentialCleanup) bool {
		return owners[entry.Reference] != catalog
	})
	if len(catalog.records) == 0 && len(pending) == len(catalog.credentialCleanup) {
		return nil
	}
	for _, record := range catalog.records {
		if record.reference != "" && owners[record.reference] == catalog {
			pending = append(pending, credentialCleanup{Scope: catalog.walletScope, Reference: record.reference})
		}
	}
	return catalog.commitCatalog(ctx, make(map[connectionconfig.ID]catalogRecord), pending, false)
}

func (catalog *Catalog) drainCredentialCleanup(ctx context.Context) error {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	cleanupCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	catalog.cleanupCursor = 0
	defer func() { catalog.cleanupCursor = 0 }()
	return catalog.credentialCleanupResult(catalog.recoverCredentialBatch(cleanupCtx, len(catalog.credentialCleanup), true))
}

func (catalog *Catalog) credentialCleanupResult(err error) error {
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
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return catalog.recoverCredentialBatch(ctx, 4, false)
}

func (catalog *Catalog) recoverCredentialBatch(ctx context.Context, limit int, persistProgress bool) error {
	if catalog.backend == nil || len(catalog.credentialCleanup) == 0 {
		return nil
	}
	current := catalog.credentialCleanup
	done := make(map[credentialstore.Reference]bool)
	var outcome error
	attempted := 0
	for range min(len(current), limit) {
		if ctx.Err() != nil {
			outcome = errors.Join(outcome, ctx.Err())
			break
		}
		if err := catalog.checkFallback(ctx); err != nil {
			return errors.Join(outcome, err)
		}
		index := catalog.cleanupCursor % len(current)
		entry := current[index]
		catalog.cleanupCursor = index + 1
		attempted++
		err := knownCredentialStatus(catalog.backend.Delete(ctx, catalog.walletReference(entry.Reference)))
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
	// Explicit cleanup starts at the head of the durable queue. When its
	// deadline interrupts the batch, give unattempted items the next turn
	// even after another process reopens the catalog.
	rotate := persistProgress && attempted > 0 && attempted < len(current)
	if len(done) == 0 && !rotate {
		return outcome
	}
	if rotate {
		current = slices.Concat(current[attempted:], current[:attempted])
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
