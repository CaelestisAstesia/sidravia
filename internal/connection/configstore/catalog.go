package configstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/connection/credential"
	"sidravia/internal/document"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/layout"
)

const catalogFileSizeLimit int64 = 1 * 1024 * 1024

type catalogRecord struct {
	configuration connectionconfig.Configuration
	password      string
	reference     credentialstore.Reference
	version       string
}

// AutoLoginConflict is returned when enabling AutoLogin would result in more
// than one automatic-login Configuration. The stable IPC code is
// configuration_auto_login_conflict.
type AutoLoginConflict struct{}

func (AutoLoginConflict) Error() string {
	return "another configuration already enables automatic login"
}

// Catalog owns saved configurations and their passwords as one persisted aggregate.
// Get and List return public configuration copies; only Resolve returns credential.
type Catalog struct {
	mu                 sync.Mutex // serializes record updates, persistence and migration/consent state
	store              securefile.SensitiveStore
	path               string
	records            map[connectionconfig.ID]catalogRecord
	ordinary           atomic.Pointer[ordinaryAutomationState]
	unprotectedConsent bool
	migrationOriginal  []byte
	migrationBackup    string
	displacedAlpha     *[sha256.Size]byte
	fallbackPath       string
	fallbackHash       [sha256.Size]byte
	fallbackExists     bool
	backend            credentialstore.Backend
	walletScope        string
	foreignCleanup     []credentialCleanup
	keyringOnly        bool
	credentialCleanup  []credentialCleanup
	cleanupCursor      int
	cleanupWake        chan struct{}
}

func OpenCatalog(ctx context.Context, store securefile.SensitiveStore, path string) (*Catalog, error) {
	return openCatalog(ctx, store, path, nil, "", false)
}

// OpenCatalogWithCredentials opens the current format at its private path.
// Alpha records and keyring references are never imported implicitly.
func OpenCatalogWithCredentials(ctx context.Context, store securefile.SensitiveStore, path string, backend credentialstore.Backend) (*Catalog, error) {
	if backend == nil {
		return nil, catalogInvalidArgument(nil)
	}
	return openCatalog(ctx, store, path, backend, "", false)
}

// OpenKeyringOnlyCatalog requires a private catalog containing only credential
// references. Neither caller preferences nor provider absence may relax it.
func OpenKeyringOnlyCatalog(ctx context.Context, store securefile.SensitiveStore, path string, backend credentialstore.Backend) (*Catalog, error) {
	catalog, err := OpenCatalogWithCredentials(ctx, store, path, backend)
	if err != nil {
		return nil, err
	}
	return requireKeyring(catalog)
}

func requireKeyring(catalog *Catalog) (*Catalog, error) {
	for _, record := range catalog.records {
		if record.reference == "" {
			return nil, document.NewFailure(document.FailurePermissionDenied, nil)
		}
	}
	catalog.keyringOnly = true
	return catalog, nil
}

// OpenActiveCatalog is for the daemon only. Inspection and cleanup always
// open exactly one specified path, without fallback.
func OpenActiveCatalog(ctx context.Context, store securefile.SensitiveStore, paths layout.Layout, backend credentialstore.Backend, service bool) (*Catalog, error) {
	path, previous := paths.ConfigurationsPath, paths.PreviousCatalog(service)
	if service && paths.Mode != layout.ModeInstalled {
		return nil, catalogInvalidArgument(nil)
	}
	if backend == nil || !filepath.IsAbs(previous) || previous == path {
		return nil, catalogInvalidArgument(nil)
	}
	c, err := openCatalog(ctx, store, path, backend, previous, paths.Mode == layout.ModePortable)
	if err != nil {
		return nil, err
	}
	if !service {
		return c, nil
	}
	if c.displacedAlpha != nil {
		return nil, document.NewFailure(document.FailurePermissionDenied, nil)
	}
	return requireKeyring(c)
}

func openCatalog(ctx context.Context, store securefile.SensitiveStore, path string, backend credentialstore.Backend, previous string, portable bool) (*Catalog, error) {
	if store == nil || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, catalogInvalidArgument(nil)
	}
	if err := validateCatalogContext(ctx); err != nil {
		return nil, err
	}
	if backend != nil && store.ProtectionStatus() != securefile.ProtectionProtected {
		return nil, document.NewFailure(document.FailurePermissionDenied, nil)
	}
	data, exists, err := store.Read(ctx, path, catalogFileSizeLimit)
	if err != nil {
		return nil, err
	}
	if backend != nil && store.ProtectionStatus() != securefile.ProtectionProtected {
		return nil, document.NewFailure(document.FailurePermissionDenied, nil)
	}
	var displaced *[sha256.Size]byte
	fallback := !exists
	if previous != "" {
		if exists {
			// Only a fully validated pre-credential catalog may be displaced.
			// Malformed and future documents must never silently fall back.
			if _, _, _, e := decodeCatalog(data, true); e != nil {
				if _, _, _, legacyErr := decodeCatalog(data, false); legacyErr != nil {
					return nil, e
				}
				digest := sha256.Sum256(data)
				displaced = &digest
			}
		}
		if !exists || displaced != nil {
			data, exists, err = store.Read(ctx, previous, catalogFileSizeLimit)
			if err != nil {
				return nil, err
			}
			if store.ProtectionStatus() != securefile.ProtectionProtected {
				return nil, document.NewFailure(document.FailurePermissionDenied, nil)
			}
		}
	}
	records := make(map[connectionconfig.ID]catalogRecord)
	var cleanup []credentialCleanup
	var ordinary *OrdinaryAutomation
	if exists {
		records, cleanup, ordinary, err = decodeCatalog(data, backend != nil)
		if err != nil {
			return nil, err
		}
	}
	for id, record := range records {
		version, err := newConfigurationVersion()
		if err != nil {
			return nil, err
		}
		record.version = version
		records[id] = record
	}
	catalog := &Catalog{store: store, path: path, displacedAlpha: displaced, records: records, backend: backend}
	if portable {
		digest := sha256.Sum256([]byte(path))
		catalog.walletScope = hex.EncodeToString(digest[:16])
	}
	// A moved catalog may contain unfinished operations from the old
	// directory. Preserve those on disk without scheduling them here.
	for _, entry := range cleanup {
		if entry.Scope == catalog.walletScope {
			catalog.credentialCleanup = append(catalog.credentialCleanup, entry)
		} else if portable {
			catalog.foreignCleanup = append(catalog.foreignCleanup, entry)
		} else {
			return nil, document.NewFailure(document.FailureInvalidDocument, nil)
		}
	}
	if previous != "" && (displaced != nil || fallback) {
		catalog.fallbackPath = previous
		catalog.fallbackHash = sha256.Sum256(data)
		catalog.fallbackExists = exists
	}
	if ordinary == nil {
		catalog.ordinary.Store(&ordinaryAutomationState{value: legacyOrdinaryAutomation(records)})
	} else {
		catalog.ordinary.Store(&ordinaryAutomationState{value: *ordinary, explicit: true})
	}
	if backend != nil {
		catalog.cleanupWake = make(chan struct{}, 1)
		catalog.signalCredentialCleanup()
	}
	if exists && backend == nil {
		// decodeCatalogDocument already validated this envelope and version.
		var envelope catalogDocumentEnvelope
		if err := json.Unmarshal(data, &envelope); err != nil {
			return nil, document.NewFailure(document.FailureInvalidDocument, err)
		}
		if *envelope.SchemaVersion < catalogSchemaVersion4 {
			catalog.migrationOriginal = append([]byte(nil), data...)
		}
	}
	return catalog, nil
}

func (catalog *Catalog) Get(ctx context.Context, id connectionconfig.ID) (connectionconfig.Configuration, error) {
	if !id.Valid() {
		return connectionconfig.Configuration{}, catalogInvalidArgument(nil)
	}
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	record, exists := catalog.records[id]
	if !exists {
		return connectionconfig.Configuration{}, document.NewFailure(document.FailureNotFound, nil)
	}
	return record.configuration.Clone(), nil
}

// Version is an opaque edit baseline valid only for this catalog generation.
func (catalog *Catalog) Version(ctx context.Context, id connectionconfig.ID) (string, error) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return "", err
	}
	record, ok := catalog.records[id]
	if !ok {
		return "", document.NewFailure(document.FailureNotFound, nil)
	}
	return record.version, nil
}

func newConfigurationVersion() (string, error) {
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", entropy), nil
}

// HasRecord reports whether the catalog owns the Configuration aggregate. It
// deliberately does not expose the private password field.
func (catalog *Catalog) HasRecord(ctx context.Context, id connectionconfig.ID) (bool, error) {
	if !id.Valid() {
		return false, catalogInvalidArgument(nil)
	}
	if err := validateCatalogContext(ctx); err != nil {
		return false, err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return false, err
	}
	_, exists := catalog.records[id]
	return exists, nil
}

func (catalog *Catalog) List(ctx context.Context) ([]connectionconfig.Configuration, error) {
	if err := validateCatalogContext(ctx); err != nil {
		return nil, err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return nil, err
	}
	ids := sortedConfigurationIDs(catalog.records)
	result := make([]connectionconfig.Configuration, 0, len(ids))
	for _, id := range ids {
		result = append(result, catalog.records[id].configuration.Clone())
	}
	return result, nil
}

func sortedConfigurationIDs(records map[connectionconfig.ID]catalogRecord) []connectionconfig.ID {
	ids := make([]connectionconfig.ID, 0, len(records))
	for id := range records {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (catalog *Catalog) Create(ctx context.Context, value connectionconfig.Configuration, password string, allowUnprotected bool) (connectionconfig.Configuration, error) {
	return catalog.CreateWithStorage(ctx, value, password, CreateOptions{AllowInsecureStorage: allowUnprotected})
}

type CreateOptions struct {
	AllowInsecureStorage  bool
	StorageMode           StorageMode
	KeepOrdinarySelection bool
}

func (catalog *Catalog) CreateWithStorage(ctx context.Context, value connectionconfig.Configuration, password string, options CreateOptions) (connectionconfig.Configuration, error) {
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	if value.ConfigurationID == "" {
		var err error
		value.ConfigurationID, err = catalog.nextConfigurationID()
		if err != nil {
			return connectionconfig.Configuration{}, err
		}
	}
	if err := value.Validate(); err != nil {
		return connectionconfig.Configuration{}, catalogInvalidArgument(err)
	}
	if _, exists := catalog.records[value.ConfigurationID]; exists {
		return connectionconfig.Configuration{}, document.NewFailure(document.FailureConflict, nil)
	}
	if value.AutoLogin {
		for _, existing := range catalog.records {
			if existing.configuration.AutoLogin {
				return connectionconfig.Configuration{}, AutoLoginConflict{}
			}
		}
	}
	candidate := cloneRecords(catalog.records)
	candidate[value.ConfigurationID] = catalogRecord{configuration: value.Clone()}
	var ordinary *OrdinaryAutomation
	if options.KeepOrdinarySelection {
		next := catalog.OrdinaryAutomation()
		if next.SelectedConfigurationID == "" {
			next.SelectedConfigurationID = value.ConfigurationID
		}
		ordinary = &next
	}
	if err := catalog.saveCredential(ctx, candidate, value.ConfigurationID, password, options.AllowInsecureStorage, options.StorageMode, ordinary); err != nil {
		return connectionconfig.Configuration{}, err
	}
	return value.Clone(), nil
}

func (catalog *Catalog) nextConfigurationID() (connectionconfig.ID, error) {
	for range 8 {
		var entropy [16]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return "", fmt.Errorf("generate configuration ID: %w", err)
		}
		candidate := connectionconfig.ID(fmt.Sprintf("cfg-%x", entropy))
		if _, exists := catalog.records[candidate]; !exists {
			return candidate, nil
		}
	}
	return "", document.NewFailure(document.FailureConflict, nil)
}

type Update struct {
	connectionconfig.Patch
	ExpectedVersion      string
	Password             *string
	AllowInsecureStorage bool
	StorageMode          StorageMode
}

func (catalog *Catalog) Update(ctx context.Context, id connectionconfig.ID, update Update) (connectionconfig.Configuration, error) {
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	if !id.Valid() || update.Password == nil && (update.Patch.Empty() || update.StorageMode != "") {
		return connectionconfig.Configuration{}, catalogInvalidArgument(nil)
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	record, exists := catalog.records[id]
	if !exists {
		return connectionconfig.Configuration{}, document.NewFailure(document.FailureNotFound, nil)
	}
	if update.ExpectedVersion != "" && record.version != update.ExpectedVersion {
		return connectionconfig.Configuration{}, ErrVersionConflict
	}
	record.configuration = update.Patch.Apply(record.configuration)
	if err := record.configuration.Validate(); err != nil {
		return connectionconfig.Configuration{}, catalogInvalidArgument(err)
	}
	if update.AutoLogin != nil && *update.AutoLogin {
		for existingID, existing := range catalog.records {
			if existingID != id && existing.configuration.AutoLogin {
				return connectionconfig.Configuration{}, AutoLoginConflict{}
			}
		}
	}
	candidate := cloneRecords(catalog.records)
	candidate[id] = record
	var err error
	if update.Password == nil {
		err = catalog.commit(ctx, candidate, update.AllowInsecureStorage || catalog.unprotectedConsent)
	} else {
		err = catalog.saveCredential(ctx, candidate, id, *update.Password, update.AllowInsecureStorage, update.StorageMode, nil)
	}
	if err != nil {
		return connectionconfig.Configuration{}, err
	}
	return record.configuration.Clone(), nil
}

func (catalog *Catalog) SetPassword(ctx context.Context, id connectionconfig.ID, password string, allowUnprotected bool) (connectionconfig.Configuration, error) {
	return catalog.SetPasswordWithStorage(ctx, id, password, allowUnprotected, "")
}

func (catalog *Catalog) SetPasswordWithStorage(ctx context.Context, id connectionconfig.ID, password string, allowUnprotected bool, mode StorageMode) (connectionconfig.Configuration, error) {
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	if !id.Valid() {
		return connectionconfig.Configuration{}, catalogInvalidArgument(nil)
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, err
	}
	record, exists := catalog.records[id]
	if !exists {
		return connectionconfig.Configuration{}, document.NewFailure(document.FailureNotFound, nil)
	}
	candidate := cloneRecords(catalog.records)
	if err := catalog.saveCredential(ctx, candidate, id, password, allowUnprotected, mode, nil); err != nil {
		return connectionconfig.Configuration{}, err
	}
	return record.configuration.Clone(), nil
}

type RemoveOptions struct {
	AllowInsecureStorage  bool
	KeepOrdinarySelection bool
}

func (catalog *Catalog) Delete(ctx context.Context, id connectionconfig.ID, expectedVersion string, options ...RemoveOptions) error {
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	if !id.Valid() {
		return catalogInvalidArgument(nil)
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return err
	}
	record, exists := catalog.records[id]
	if !exists {
		return document.NewFailure(document.FailureNotFound, nil)
	}
	if record.version != expectedVersion {
		return ErrVersionConflict
	}
	candidate := cloneRecords(catalog.records)
	delete(candidate, id)
	option := RemoveOptions{}
	if len(options) != 0 {
		option = options[0]
	}
	var ordinary *OrdinaryAutomation
	if option.KeepOrdinarySelection {
		current := catalog.ordinary.Load()
		next := current.value
		if next.SelectedConfigurationID == id {
			next.SelectedConfigurationID = selectionAfterRemoval(sortedConfigurationIDs(catalog.records), id)
			ordinary = &next
		} else if !current.explicit && legacyOrdinaryAutomation(candidate) != next {
			// Deleting another record must not change the inherited selection or
			// switches, even when the removal resolves a legacy login conflict.
			ordinary = &next
		}
	}
	if catalog.backend == nil {
		return catalog.commitCatalog(ctx, candidate, catalog.credentialCleanup, option.AllowInsecureStorage, ordinary)
	}
	cleanup := catalog.appendCredentialCleanup(catalog.credentialCleanup, record.reference, false)
	if err := catalog.commitCatalog(ctx, candidate, cleanup, false, ordinary); err != nil {
		return err
	}
	catalog.tryCredentialCleanup(ctx)
	return nil
}

// The ID exists in the ordered list captured before deletion.
func selectionAfterRemoval(ids []connectionconfig.ID, id connectionconfig.ID) connectionconfig.ID {
	index, _ := slices.BinarySearch(ids, id)
	switch {
	case index+1 < len(ids):
		return ids[index+1]
	case index > 0:
		return ids[index-1]
	default:
		return ""
	}
}

func (catalog *Catalog) Resolve(ctx context.Context, id connectionconfig.ID) (connectionconfig.Configuration, credential.AuthenticationCredential, error) {
	if err := validateCatalogContext(ctx); err != nil {
		return connectionconfig.Configuration{}, credential.AuthenticationCredential{}, err
	}
	if !id.Valid() {
		return connectionconfig.Configuration{}, credential.AuthenticationCredential{}, catalogInvalidArgument(nil)
	}
	catalog.mu.Lock()
	record, exists := catalog.records[id]
	catalog.mu.Unlock()
	if !exists {
		return connectionconfig.Configuration{}, credential.AuthenticationCredential{}, document.NewFailure(document.FailureNotFound, nil)
	}
	password := record.password
	if record.reference != "" {
		secret, err := catalog.backend.Read(ctx, catalog.walletReference(record.reference))
		if err != nil {
			return connectionconfig.Configuration{}, credential.AuthenticationCredential{}, knownCredentialStatus(err)
		}
		// Credential references are immutable. Discard a read overtaken by an edit.
		version, versionErr := catalog.Version(ctx, id)
		if versionErr != nil || version != record.version {
			clear(secret)
			if versionErr != nil {
				return connectionconfig.Configuration{}, credential.AuthenticationCredential{}, versionErr
			}
			return connectionconfig.Configuration{}, credential.AuthenticationCredential{}, ErrVersionConflict
		}
		password = string(secret)
		clear(secret)
	}
	return record.configuration.Clone(), credential.AuthenticationCredential{Username: record.configuration.Username, Password: password}, nil
}

func (catalog *Catalog) StorageProtection() securefile.ProtectionStatus {
	return catalog.store.ProtectionStatus()
}

var ErrVersionConflict = errors.New("configuration version changed")

func (catalog *Catalog) commit(ctx context.Context, candidate map[connectionconfig.ID]catalogRecord, allow bool) error {
	return catalog.commitCatalog(ctx, candidate, catalog.credentialCleanup, allow)
}

func (catalog *Catalog) commitCatalog(ctx context.Context, candidate map[connectionconfig.ID]catalogRecord, cleanup []credentialCleanup, allow bool, proposed ...*OrdinaryAutomation) error {
	if len(proposed) != 0 && proposed[0] != nil {
		return catalog.commitWithOrdinary(ctx, candidate, cleanup, proposed[0], allow)
	}
	var ordinary *OrdinaryAutomation
	current := catalog.ordinary.Load()
	next := current.value
	if current.explicit {
		if _, found := candidate[next.SelectedConfigurationID]; !found {
			next.SelectedConfigurationID = ""
		}

		ordinary = &next
	}
	return catalog.commitWithOrdinary(ctx, candidate, cleanup, ordinary, allow)
}

// checkFallback guards the transition from a previous file before
// replacing the catalog or retiring any of its pending credentials.
func (catalog *Catalog) checkFallback(ctx context.Context) error {
	if catalog.fallbackPath == "" {
		return nil
	}
	source, exists, err := catalog.store.Read(ctx, catalog.fallbackPath, catalogFileSizeLimit)
	if err != nil {
		return err
	}
	if exists != catalog.fallbackExists || sha256.Sum256(source) != catalog.fallbackHash {
		return document.NewFailure(document.FailureConflict, nil)
	}
	// Replace only the validated obsolete file seen at open, or an
	// absent target. Never preserve a second permanent plaintext copy.
	current, exists, err := catalog.store.Read(ctx, catalog.path, catalogFileSizeLimit)
	if err != nil {
		return err
	}
	if exists != (catalog.displacedAlpha != nil) || (exists && sha256.Sum256(current) != *catalog.displacedAlpha) {
		return document.NewFailure(document.FailureConflict, nil)
	}
	return nil
}

func (catalog *Catalog) commitWithOrdinary(ctx context.Context, candidate map[connectionconfig.ID]catalogRecord, cleanup []credentialCleanup, ordinary *OrdinaryAutomation, allow bool) error {
	for id, record := range candidate {
		old, exists := catalog.records[id]
		if !exists || !reflect.DeepEqual(old, record) {
			version, err := newConfigurationVersion()
			if err != nil {
				return err
			}
			record.version = version
			candidate[id] = record
		}
	}
	if catalog.backend != nil {
		if catalog.store.ProtectionStatus() != securefile.ProtectionProtected {
			return document.NewFailure(document.FailurePermissionDenied, nil)
		}
		allow = false
	}
	pending := cleanup
	if len(catalog.foreignCleanup) > 0 {
		pending = slices.Concat(cleanup, catalog.foreignCleanup)
	}
	data, err := encodeCatalogDocument(candidate, pending, ordinary)
	if err != nil {
		return err
	}
	// Reject an oversized candidate before creating even a recovery file.
	if int64(len(data))+1 > catalogFileSizeLimit {
		return document.NewFailure(document.FailureSizeLimitExceeded, nil)
	}
	if catalog.fallbackPath != "" {
		if err := catalog.checkFallback(ctx); err != nil {
			return err
		}
	} else if ordinary != nil && !catalog.ordinary.Load().explicit && len(catalog.migrationOriginal) == 0 {
		original, exists, err := catalog.store.Read(ctx, catalog.path, catalogFileSizeLimit)
		if err != nil {
			return err
		}
		if exists {
			catalog.migrationOriginal = original
		}
	}
	if len(catalog.migrationOriginal) > 0 {
		if err := catalog.preserveBeforeMigration(ctx, allow); err != nil {
			return err
		}
	}
	// The store applies catalogFileSizeLimit to the exact bytes it persists and
	// re-reads, so a candidate that could not be read back is rejected before any
	// replacement and before the in-memory authority is committed.
	// Only migration needs the additional durability result. A store without
	// that result can still commit, but cannot authorize removing the recovery copy.
	type confirmedReplacer interface {
		ReplaceSensitiveConfirmed(context.Context, string, []byte, int64, bool) (bool, error)
	}
	if store, ok := catalog.store.(confirmedReplacer); ok && catalog.migrationBackup != "" {
		confirmed, err := store.ReplaceSensitiveConfirmed(ctx, catalog.path, data, catalogFileSizeLimit, allow)
		if err != nil {
			return err
		}
		if confirmed {
			catalog.removeMigrationBackup(context.WithoutCancel(ctx), data)
		}
	} else if err := catalog.store.ReplaceSensitive(ctx, catalog.path, data, catalogFileSizeLimit, allow); err != nil {
		return err
	}
	catalog.fallbackPath = ""
	catalog.displacedAlpha = nil
	catalog.migrationOriginal = nil
	catalog.migrationBackup = ""
	catalog.records = candidate
	previous := catalog.ordinary.Load()
	next := ordinaryAutomationState{explicit: ordinary != nil, loginRevision: previous.loginRevision}
	if ordinary == nil {
		next.value = legacyOrdinaryAutomation(candidate)
	} else {
		next.value = *ordinary
	}
	if next.value.AutoLogin != previous.value.AutoLogin ||
		next.value.SelectedConfigurationID != previous.value.SelectedConfigurationID {
		next.loginRevision++
	}
	catalog.ordinary.Store(&next)
	catalog.credentialCleanup = cleanup
	catalog.signalCredentialCleanup()
	catalog.unprotectedConsent = allow && catalog.store.ProtectionStatus() == securefile.ProtectionUnprotected
	return nil
}

// preserveBeforeMigration uses the catalog protection policy and preserves the
// exact source bytes. A retry can reuse the copy made by this catalog instance.
func (catalog *Catalog) preserveBeforeMigration(ctx context.Context, allow bool) error {
	unchanged := func() error {
		current, exists, err := catalog.store.Read(ctx, catalog.path, catalogFileSizeLimit)
		if err != nil {
			return err
		}
		if !exists || !bytes.Equal(current, catalog.migrationOriginal) {
			return document.NewFailure(document.FailureConflict, nil)
		}
		return nil
	}
	if err := unchanged(); err != nil {
		return err
	}
	if catalog.migrationBackup != "" {
		backup, exists, err := catalog.store.Read(ctx, catalog.migrationBackup, catalogFileSizeLimit)
		if err != nil {
			return err
		}
		if exists {
			if !bytes.Equal(backup, catalog.migrationOriginal) {
				return document.NewFailure(document.FailureConflict, nil)
			}
			return unchanged()
		}
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return document.NewFailure(document.FailureAtomicWrite, err)
	}
	name := ".configurations.backup-" + hex.EncodeToString(entropy[:]) + ".json"
	backup := filepath.Join(filepath.Dir(catalog.path), name)
	if err := catalog.store.PreserveSensitive(ctx, backup, catalog.migrationOriginal, catalogFileSizeLimit, allow); err != nil {
		return err
	}
	catalog.migrationBackup = backup
	return unchanged()
}

// The replacement is already committed. Report cleanup trouble without
// returning an error that would make callers treat the migration as failed.
func (catalog *Catalog) removeMigrationBackup(ctx context.Context, candidate []byte) {
	if catalog.migrationBackup == "" {
		return
	}
	actual, exists, err := catalog.store.Read(ctx, catalog.path, catalogFileSizeLimit)
	if err == nil && exists && bytes.Equal(bytes.TrimSpace(actual), candidate) {
		backup, exists, err := catalog.store.Read(ctx, catalog.migrationBackup, catalogFileSizeLimit)
		if err == nil && !exists {
			return
		}
		if err == nil && bytes.Equal(backup, catalog.migrationOriginal) {
			err = os.Remove(catalog.migrationBackup)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				return
			}
		}
	}
	slog.Warn("configuration migration backup cleanup could not be completed")
}

func cloneRecords(source map[connectionconfig.ID]catalogRecord) map[connectionconfig.ID]catalogRecord {
	result := make(map[connectionconfig.ID]catalogRecord, len(source))
	for id, record := range source {
		record.configuration = record.configuration.Clone()
		result[id] = record
	}
	return result
}

func validateCatalogContext(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		var cause error
		if ctx != nil {
			cause = ctx.Err()
		}
		return catalogInvalidArgument(cause)
	}
	return nil
}

func catalogInvalidArgument(cause error) error {
	return document.NewFailure(document.FailureInvalidArgument, cause)
}
