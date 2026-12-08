// Package sealedfile keeps one small file encrypted at rest. The AES-256-GCM
// key is 32 random bytes held by internal/secretstore (DPAPI or the OS
// keychain). Unlike the secret store's own callers, a sealed file never falls
// back to a plaintext key: when the store cannot protect the key, Open fails
// with the cause.
//
// Layout: <dataRoot>/secure/<name>.key holds the protected key wire string;
// <dataRoot>/secure/<name>.sealed holds version byte 1, a 12-byte nonce, then
// the ciphertext, authenticated with AAD "gormlin-sealedfile-v1:"+name.
// <dataRoot>/secure/<name>.removing marks a Remove that has not finished: until
// it is gone, Open finishes the removal and never reads what it marks.
package sealedfile

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/secretstore"
)

const (
	// MaxPlaintext is the largest plaintext Write accepts.
	MaxPlaintext = 8 << 20
	version      = 1
	keyLen       = 32
	aadPrefix    = "gormlin-sealedfile-v1:"
)

var nameRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// File is one sealed file. Its methods may run on any goroutine: a Write publishes under the same lock Remove
// deletes under, so no Write lands after a Remove begins.
type File struct {
	name     string
	dataPath string
	keyPath  string
	markPath string
	wire     string
	aead     cipher.AEAD

	mu      sync.Mutex
	removed bool // set by Remove: the key is gone from disk, so this File may not read or write again
}

// ErrRemovalPending refuses Open while a Remove that did not finish is still marked on disk and cannot be finished
// now. Nothing it marks is read until it is.
var ErrRemovalPending = errors.New("sealedfile: an earlier removal is not finished, so the file is not read")

// The secret store, the file removal and the publish point are seams for tests; production uses the OS.
var (
	protectKey   = secretstore.Protect
	unprotectKey = secretstore.Unprotect
	isProtected  = secretstore.IsProtected
	deleteKey    = secretstore.Delete
	removeFile   = os.Remove
	beforeRename func(path string) // called with the destination just before a write is published
)

// errRemoved refuses use of a File after Remove. Its key no longer exists on
// disk, so a Write would seal data that no later Open could read; the caller
// must Open again, which creates a fresh key.
var errRemoved = errors.New("sealedfile: file was removed; Open it again before reading or writing")

func secretID(name, root string) string {
	sum := sha256.Sum256([]byte(root))
	return "gormlin-sealed:" + name + ":" + hex.EncodeToString(sum[:])[:12]
}

// locate names the secure directory and the files of name under dataRoot.
func locate(dataRoot, name string) (root, dir, dataPath, keyPath, markPath string, err error) {
	if !nameRe.MatchString(name) {
		return "", "", "", "", "", fmt.Errorf("sealedfile: name %q must match [a-z0-9-]{1,40}", name)
	}
	if root, err = filepath.Abs(dataRoot); err != nil {
		return "", "", "", "", "", fmt.Errorf("sealedfile: data root: %w", err)
	}
	root = filepath.Clean(root)
	dir = filepath.Join(root, "secure")
	return root, dir, filepath.Join(dir, name+".sealed"), filepath.Join(dir, name+".key"), filepath.Join(dir, name+".removing"), nil
}

// Present reports whether name's data file, key file or an unfinished removal is
// on disk, creating nothing, so a caller can skip Open (which creates a key) when
// nothing exists.
func Present(dataRoot, name string) (bool, error) {
	_, _, dataPath, keyPath, markPath, err := locate(dataRoot, name)
	if err != nil {
		return false, err
	}
	for _, p := range []string{dataPath, keyPath, markPath} {
		if _, err := os.Stat(p); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("sealedfile: stat: %w", err)
		}
	}
	return false, nil
}

// Open loads or creates the key for name under dataRoot. An error means the
// file cannot be used safely; it names the cause and never falls back.
func Open(dataRoot, name string) (*File, error) {
	root, dir, dataPath, keyPath, markPath, err := locate(dataRoot, name)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("sealedfile: create secure directory: %w", err)
	}
	if _, err := os.Stat(markPath); err == nil {
		if err := finishRemoval(dataPath, keyPath, markPath, ""); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrRemovalPending, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %v", ErrRemovalPending, err)
	}
	f := &File{name: name, dataPath: dataPath, keyPath: keyPath, markPath: markPath}
	key, err := f.loadOrCreateKey(secretID(name, root))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("sealedfile: cipher: %w", err)
	}
	if f.aead, err = cipher.NewGCM(block); err != nil {
		return nil, fmt.Errorf("sealedfile: gcm: %w", err)
	}
	return f, nil
}

func (f *File) loadOrCreateKey(id string) ([]byte, error) {
	raw, err := os.ReadFile(f.keyPath)
	switch {
	case err == nil:
		wire := strings.TrimSpace(string(raw))
		if !isProtected(wire) {
			return nil, errors.New("sealedfile: key file is not protected by the OS secret store; refusing plaintext key")
		}
		key, protected, err := unprotectKey(wire)
		if err != nil {
			return nil, fmt.Errorf("sealedfile: secret store could not open the key: %w", err)
		}
		if !protected || len(key) != keyLen {
			return nil, errors.New("sealedfile: key file does not hold a 32-byte protected key")
		}
		f.wire = wire
		return key, nil
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("sealedfile: read key file: %w", err)
	}
	key := make([]byte, keyLen)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("sealedfile: generate key: %w", err)
	}
	wire, err := protectKey(id, key)
	if err != nil {
		return nil, fmt.Errorf("sealedfile: OS secret store unavailable: %w", err)
	}
	if !isProtected(wire) {
		return nil, errors.New("sealedfile: secret store returned an unprotected key; refusing")
	}
	if err := atomicWrite(f.keyPath, []byte(wire)); err != nil {
		return nil, fmt.Errorf("sealedfile: write key file: %w", err)
	}
	f.wire = wire
	return key, nil
}

// Write replaces the sealed file with plain atomically. It publishes under the lock Remove holds, so it is
// refused, never landed, once a Remove has begun.
func (f *File) Write(plain []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removed {
		return errRemoved
	}
	if len(plain) > MaxPlaintext {
		return fmt.Errorf("sealedfile: plaintext of %d bytes exceeds the %d byte (8 MiB) bound", len(plain), MaxPlaintext)
	}
	nonce := make([]byte, f.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("sealedfile: nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plain)+f.aead.Overhead())
	out = append(out, version)
	out = append(out, nonce...)
	out = f.aead.Seal(out, nonce, plain, []byte(aadPrefix+f.name))
	if err := atomicWrite(f.dataPath, out); err != nil {
		return fmt.Errorf("sealedfile: write: %w", err)
	}
	return nil
}

// Read returns the plaintext, os.ErrNotExist when no data file exists, or an
// error when the file is tampered with, sealed under another name, or sealed
// under a different key.
func (f *File) Read() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removed {
		return nil, errRemoved
	}
	raw, err := os.ReadFile(f.dataPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("sealedfile: read: %w", err)
	}
	ns := f.aead.NonceSize()
	if len(raw) < 1+ns+f.aead.Overhead() {
		return nil, errors.New("sealedfile: file is truncated")
	}
	if raw[0] != version {
		return nil, fmt.Errorf("sealedfile: unknown version %d", raw[0])
	}
	plain, err := f.aead.Open(nil, raw[1:1+ns], raw[1+ns:], []byte(aadPrefix+f.name))
	if err != nil {
		return nil, errors.New("sealedfile: authentication failed: file was altered, sealed under another name, or the key is wrong")
	}
	return plain, nil
}

// Remove deletes the data file and key file and any keychain item. Missing
// files are not an error. No Write publishes once it begins, and the File may
// not be used after it, even when it fails.
//
// A mark goes down first and comes up last. When a deletion fails, the mark
// stays, and every later Open finishes the removal before it reads anything,
// or refuses with ErrRemovalPending. The key goes before the data: without it
// the data can never be read again.
func (f *File) Remove() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = true
	if err := finishRemoval(f.dataPath, f.keyPath, f.markPath, f.wire); err != nil {
		return fmt.Errorf("sealedfile: remove: %w", err)
	}
	return nil
}

// Discard removes name under dataRoot without opening it: it needs neither the key nor the OS secret store to say
// the file must go. The removal mark is written first and durably, so even when the secret store or a file removal
// fails, every later Open finishes the removal before it reads anything, or refuses with ErrRemovalPending, across
// restarts. With nothing on disk it writes nothing. An error says the removal did not finish; whether the intent is
// on disk is then MarkedForRemoval's to say.
func Discard(dataRoot, name string) error {
	_, dir, dataPath, keyPath, markPath, err := locate(dataRoot, name)
	if err != nil {
		return err
	}
	present, err := Present(dataRoot, name)
	if err != nil {
		// Unknown is not absent: mark it anyway.
		present = true
	}
	if !present {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("sealedfile: discard: secure directory: %w", err)
	}
	if err := finishRemoval(dataPath, keyPath, markPath, ""); err != nil {
		return fmt.Errorf("sealedfile: discard: %w", err)
	}
	return nil
}

// MarkedForRemoval reports whether an unfinished removal of name is marked on disk.
func MarkedForRemoval(dataRoot, name string) bool {
	_, _, _, _, markPath, err := locate(dataRoot, name)
	if err != nil {
		return false
	}
	_, err = os.Stat(markPath)
	return err == nil
}

// finishRemoval deletes the key file, the data file and the keychain item (wire, or the key file's own when wire
// is "", or the one an earlier attempt kept in the mark), under a mark that comes up only once all of them are gone.
func finishRemoval(dataPath, keyPath, markPath, wire string) error {
	var errs []error
	if wire == "" {
		if raw, err := os.ReadFile(keyPath); err == nil {
			wire = strings.TrimSpace(string(raw))
		} else if raw, err := os.ReadFile(markPath); err == nil {
			// An earlier attempt removed the key file but not the secret-store item: the mark kept its wire.
			wire = strings.TrimSpace(string(raw))
		}
	}
	// The mark goes down before anything is removed, and keeps the key's wire (already protected by the secret
	// store, so it reveals nothing) so a later attempt can still delete the secret-store item.
	markErr := atomicWrite(markPath, []byte(wire))
	for _, p := range []string{keyPath, dataPath} {
		if err := removeFile(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if wire != "" && isProtected(wire) {
		if err := deleteKey(wire); err != nil {
			errs = append(errs, fmt.Errorf("secret store: %w", err))
		}
	}
	if len(errs) > 0 {
		if markErr != nil {
			errs = append(errs, fmt.Errorf("the unfinished removal could not be marked on disk: %w", markErr))
		}
		return errors.Join(errs...)
	}
	// Everything the mark guards is gone. A mark that stays only makes the next Open look again.
	_ = removeFile(markPath)
	return nil
}

// atomicWrite replaces path via a temp file in the same directory, fsync, rename.
func atomicWrite(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if beforeRename != nil {
		beforeRename(path)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
