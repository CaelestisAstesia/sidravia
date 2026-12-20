package securefile

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/document"
)

// Migration protects an in-place change of a sensitive file. The owner
// serializes access and keeps the same migration across failed attempts.
type Migration struct {
	store    SensitiveStore
	path     string
	limit    int64
	original []byte
	backup   string
}

func NewMigration(store SensitiveStore, path string, limit int64, original []byte) *Migration {
	return &Migration{store: store, path: path, limit: limit, original: bytes.Clone(original)}
}

// Commit preserves the exact original before replacement. A visible but
// unconfirmed commit must keep its recovery copy and must not be retried.
func (m *Migration) Commit(ctx context.Context, data []byte, allow bool) error {
	if persistedSize(data) > m.limit {
		return document.NewFailure(document.FailureSizeLimitExceeded, nil)
	}
	if err := m.preserve(ctx, allow); err != nil {
		return err
	}
	type confirmedReplacer interface {
		ReplaceSensitiveConfirmed(context.Context, string, []byte, int64, bool) (bool, error)
	}
	store, ok := m.store.(confirmedReplacer)
	if !ok {
		return m.store.ReplaceSensitive(ctx, m.path, data, m.limit, allow)
	}
	confirmed, err := store.ReplaceSensitiveConfirmed(ctx, m.path, data, m.limit, allow)
	if err == nil && confirmed {
		m.removeBackup(context.WithoutCancel(ctx), data)
	}
	return err
}

func (m *Migration) preserve(ctx context.Context, allow bool) error {
	unchanged := func() error {
		current, exists, err := m.store.Read(ctx, m.path, m.limit)
		if err != nil {
			return err
		}
		if !exists || !bytes.Equal(current, m.original) {
			return document.NewFailure(document.FailureConflict, nil)
		}
		return nil
	}
	if err := unchanged(); err != nil {
		return err
	}
	if m.backup != "" {
		backup, exists, err := m.store.Read(ctx, m.backup, m.limit)
		if err != nil {
			return err
		}
		if exists {
			if !bytes.Equal(backup, m.original) {
				return document.NewFailure(document.FailureConflict, nil)
			}
			return unchanged()
		}
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return document.NewFailure(document.FailureAtomicWrite, err)
	}
	base := filepath.Base(m.path)
	ext := filepath.Ext(base)
	name := "." + strings.TrimSuffix(base, ext) + ".backup-" + hex.EncodeToString(entropy[:]) + ext
	backup := filepath.Join(filepath.Dir(m.path), name)
	if err := m.store.PreserveSensitive(ctx, backup, m.original, m.limit, allow); err != nil {
		return err
	}
	m.backup = backup
	return unchanged()
}

// The replacement is already committed. Report cleanup trouble without
// returning an error that would make callers treat the migration as failed.
func (m *Migration) removeBackup(ctx context.Context, candidate []byte) {
	if m.backup == "" {
		return
	}
	actual, exists, err := m.store.Read(ctx, m.path, m.limit)
	if err == nil && exists && bytes.Equal(bytes.TrimSpace(actual), candidate) {
		backup, exists, err := m.store.Read(ctx, m.backup, m.limit)
		if err == nil && !exists {
			return
		}
		if err == nil && bytes.Equal(backup, m.original) {
			err = os.Remove(m.backup)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				return
			}
		}
	}
	slog.Warn("document migration backup cleanup could not be completed")
}
