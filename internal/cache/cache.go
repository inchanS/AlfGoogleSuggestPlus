// Package cache is a small on-disk cache replacing wf.cached_data / cache_data.
// Entries are JSON files under Alfred's per-workflow cache directory, with
// freshness judged by file mtime.
package cache

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Dir returns Alfred's workflow cache directory, or a per-user temp fallback
// when the workflow env var is absent (e.g. local runs and tests).
func Dir() string {
	if d := os.Getenv("alfred_workflow_cache"); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("googlesuggestplus-cache-%d", os.Getuid()))
}

func path(key string) string {
	return filepath.Join(Dir(), key+".json")
}

// Key builds a filesystem-safe cache key: prefix + md5(word). The word may
// contain '/' or other path separators, so it is always hashed.
func Key(prefix, word string) string {
	sum := md5.Sum([]byte(word))
	return prefix + "_" + hex.EncodeToString(sum[:])
}

// Read returns data and timestamp from the same open file. A zero timestamp
// denotes a miss. maxAge == 0 also admits older entries.
func Read(key string, maxAge time.Duration) ([]byte, time.Time) {
	f, err := os.Open(path(key))
	if err != nil {
		return nil, time.Time{}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || (maxAge > 0 && time.Since(info.ModTime()) > maxAge) {
		return nil, time.Time{}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, time.Time{}
	}
	return data, info.ModTime()
}

// Write atomically replaces an entry. Readers see either complete version,
// including when another Script Filter process is stopped during a write.
func Write(key string, data []byte) error {
	d := Dir()
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(d, ".cache-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(d, key+".json"))
}

const retention = 24 * time.Hour

func PruneDue() bool {
	info, err := os.Stat(filepath.Join(Dir(), ".last-cleanup"))
	return err != nil || time.Since(info.ModTime()) >= retention
}

func Prune() {
	dir := Dir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".cleanup-lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil || !PruneDue() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "google_") && !strings.HasPrefix(name, ".cache-") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > retention {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
	_ = os.WriteFile(filepath.Join(dir, ".last-cleanup"), nil, 0600)
}
