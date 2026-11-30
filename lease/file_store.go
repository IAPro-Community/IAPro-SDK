// SPDX-License-Identifier: MIT

package lease

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

const (
	fileStoreVersion = 1
	maxStoreBytes    = 32 << 20
)

// FileStore is an optional same-user, same-host durable lease store. Products
// that opt into coordination must configure the same directory and keep it
// private to the current OS user (on Windows, the host must select a location
// protected by the user's ACL). It does not coordinate users on different
// hosts or protect operations from a non-participating product/provider process.
type FileStore struct {
	dir  string
	mu   sync.RWMutex
	salt []byte
}

type fileSnapshot struct {
	Version int               `json:"version"`
	Records map[string]Record `json:"records"`
}

// NewFileStore creates or opens a directory for durable lease records and
// rejects POSIX directories accessible by group or other users. The host must
// supply a per-user ACL-protected directory on Windows. The location is
// supplied by the host: the SDK does not impose a global data path, daemon,
// database, or cross-product opt-in.
func NewFileStore(dir string) (*FileStore, error) {
	if dir == "" {
		return nil, errors.New("lease store directory is required")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve lease store directory: %w", err)
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, fmt.Errorf("create lease store directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, fmt.Errorf("resolve lease store directory symlinks: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("inspect lease store directory: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("lease store path is not a directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("lease store directory must not be accessible by group or other users")
	}
	store := &FileStore{dir: resolved}
	if err := store.withLock(context.Background(), store.loadOrCreateSaltLocked); err != nil {
		return nil, err
	}
	return store, nil
}

// Load returns the current durable record. Account identity is hashed before
// persistence so owner/provider/account identifiers are not written to disk.
func (s *FileStore) Load(ctx context.Context, key Key) (Record, error) {
	if s == nil || !key.valid() {
		return Record{}, errors.New("valid lease store and resource key required")
	}
	var result Record
	err := s.withLock(ctx, func() error {
		snapshot, err := s.readLocked()
		if err != nil {
			return err
		}
		result = snapshot.Records[s.hashKey(key)]
		return nil
	})
	return result, err
}

// CompareAndSwap atomically persists a single lease generation while holding
// an OS-level exclusive lock. The fencing counter is never deleted or reset.
func (s *FileStore) CompareAndSwap(ctx context.Context, key Key, revision uint64, next Record) (bool, error) {
	if s == nil || !key.valid() {
		return false, errors.New("valid lease store and resource key required")
	}
	var swapped bool
	err := s.withLock(ctx, func() error {
		snapshot, err := s.readLocked()
		if err != nil {
			return err
		}
		keyHash := s.hashKey(key)
		old := snapshot.Records[keyHash]
		if old.Revision != revision {
			return nil
		}
		if err := validateNextRecord(old, revision, next); err != nil {
			return err
		}
		snapshot.Records[keyHash] = next
		if err := s.writeLocked(snapshot); err != nil {
			return err
		}
		swapped = true
		return nil
	})
	return swapped, err
}

func validateNextRecord(old Record, revision uint64, next Record) error {
	if revision == math.MaxUint64 || next.Revision != revision+1 || old.Fence == math.MaxUint64 {
		return ErrStale
	}
	if next.Fence != old.Fence && next.Fence != old.Fence+1 {
		return ErrStale
	}
	if next.Fence == old.Fence && next.Holder != old.Holder && next.Holder != "" {
		return ErrStale
	}
	if next.Fence == old.Fence+1 && next.Holder == "" {
		return ErrStale
	}
	if (next.Holder == "") != next.ExpiresAt.IsZero() {
		return ErrStale
	}
	return nil
}

func (s *FileStore) withLock(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lockPath := filepath.Join(s.dir, "leases.lock")
	if err := rejectNonRegular(lockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect lease lock file: %w", err)
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open lease lock file: %w", err)
	}
	defer file.Close()
	if err := rejectNonRegular(lockPath); err != nil {
		return fmt.Errorf("validate lease lock file: %w", err)
	}
	unlock, err := lockFile(ctx, file)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = unlock()
		return err
	}
	fnErr := fn()
	unlockErr := unlock()
	if fnErr != nil {
		return fnErr
	}
	if unlockErr != nil {
		return fmt.Errorf("unlock lease store: %w", unlockErr)
	}
	return nil
}

func (s *FileStore) loadOrCreateSaltLocked() error {
	path := filepath.Join(s.dir, "leases.salt")
	if err := rejectNonRegular(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect lease key salt: %w", err)
	}
	content, err := os.ReadFile(path)
	if err == nil {
		if len(content) != 32 {
			return errors.New("lease key salt has invalid length")
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return fmt.Errorf("restrict lease key salt permissions: %w", err)
		}
		s.mu.Lock()
		s.salt = append(s.salt[:0], content...)
		s.mu.Unlock()
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read lease key salt: %w", err)
	}
	dataPath := filepath.Join(s.dir, "leases.json")
	if _, dataErr := os.Lstat(dataPath); dataErr == nil {
		return errors.New("lease key salt is missing while lease records exist; refusing to reset fencing identity")
	} else if !errors.Is(dataErr, os.ErrNotExist) {
		return fmt.Errorf("inspect lease data before creating key salt: %w", dataErr)
	}
	content = make([]byte, 32)
	if _, err := rand.Read(content); err != nil {
		return fmt.Errorf("generate lease key salt: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create lease key salt: %w", err)
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return fmt.Errorf("write lease key salt: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return fmt.Errorf("sync lease key salt: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("close lease key salt: %w", err)
	}
	if err := syncDirectory(s.dir); err != nil {
		return fmt.Errorf("sync lease key salt directory entry: %w", err)
	}
	s.mu.Lock()
	s.salt = append(s.salt[:0], content...)
	s.mu.Unlock()
	return nil
}

func (s *FileStore) hashKey(key Key) string {
	encoded, _ := json.Marshal(key)
	s.mu.RLock()
	salt := append([]byte(nil), s.salt...)
	s.mu.RUnlock()
	mac := hmac.New(sha256.New, salt)
	_, _ = mac.Write(encoded)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *FileStore) readLocked() (fileSnapshot, error) {
	snapshot := fileSnapshot{Version: fileStoreVersion, Records: make(map[string]Record)}
	path := filepath.Join(s.dir, "leases.json")
	if err := rejectNonRegular(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return snapshot, nil
		}
		return fileSnapshot{}, fmt.Errorf("inspect lease data file: %w", err)
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot, nil
	}
	if err != nil {
		return fileSnapshot{}, fmt.Errorf("open lease data file: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fileSnapshot{}, fmt.Errorf("stat lease data file: %w", err)
	}
	if info.Size() > maxStoreBytes {
		return fileSnapshot{}, errors.New("lease data file exceeds maximum size")
	}
	decoder := json.NewDecoder(io.LimitReader(file, maxStoreBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return fileSnapshot{}, fmt.Errorf("decode lease data file: %w", err)
	}
	if snapshot.Version != fileStoreVersion || snapshot.Records == nil {
		return fileSnapshot{}, errors.New("unsupported or incomplete lease data file")
	}
	if len(snapshot.Records) > 100_000 {
		return fileSnapshot{}, errors.New("lease data file contains too many records")
	}
	for keyHash, record := range snapshot.Records {
		decodedHash, err := hex.DecodeString(keyHash)
		if err != nil || len(decodedHash) != sha256.Size || !validPersistedRecord(record) {
			return fileSnapshot{}, errors.New("lease data file contains an invalid record")
		}
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return fileSnapshot{}, errors.New("lease data file contains trailing JSON")
		}
		return fileSnapshot{}, fmt.Errorf("read lease data file ending: %w", err)
	}
	return snapshot, nil
}

func validPersistedRecord(record Record) bool {
	if record.Revision == 0 || record.Fence == 0 || record.Fence > record.Revision {
		return false
	}
	return (record.Holder == "") == record.ExpiresAt.IsZero()
}

func (s *FileStore) writeLocked(snapshot fileSnapshot) error {
	path := filepath.Join(s.dir, "leases.json")
	if err := rejectNonRegular(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("validate lease data destination: %w", err)
	}
	var content bytes.Buffer
	encoder := json.NewEncoder(&content)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(snapshot); err != nil {
		return fmt.Errorf("encode lease data: %w", err)
	}
	if content.Len() > maxStoreBytes {
		return errors.New("lease data exceeds maximum size")
	}
	temp, err := os.CreateTemp(s.dir, ".leases-*.tmp")
	if err != nil {
		return fmt.Errorf("create lease data temporary file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("restrict lease data permissions: %w", err)
	}
	if _, err := temp.Write(content.Bytes()); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write lease data: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("sync lease data: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close lease data: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("atomically replace lease data: %w", err)
	}
	if err := syncDirectory(s.dir); err != nil {
		return fmt.Errorf("sync lease store directory: %w", err)
	}
	return nil
}

func rejectNonRegular(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("lease store path is not a regular file")
	}
	return nil
}

// Ensure FileStore remains usable wherever a host supplies a Store.
var _ Store = (*FileStore)(nil)

// FileStore lock polling uses a small bound so cancellation does not depend on
// the platform lock syscall blocking interruptibly.
const lockPollInterval = 10 * time.Millisecond
