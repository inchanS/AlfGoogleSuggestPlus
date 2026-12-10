package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirAndKey(t *testing.T) {
	t.Setenv("alfred_workflow_cache", "")
	wantSuffix := fmt.Sprintf("googlesuggestplus-cache-%d", os.Getuid())
	if got := Dir(); !strings.HasSuffix(got, wantSuffix) {
		t.Fatalf("fallback Dir() = %q, want suffix %q", got, wantSuffix)
	}

	custom := t.TempDir()
	t.Setenv("alfred_workflow_cache", custom)
	if got := Dir(); got != custom {
		t.Fatalf("Dir() = %q, want %q", got, custom)
	}

	k1 := Key("google", "a/b/../c")
	k2 := Key("google", "a/b/../c")
	k3 := Key("google", "other")
	if k1 != k2 || k1 == k3 || !strings.HasPrefix(k1, "google_") || strings.Contains(k1, "/") {
		t.Fatalf("unexpected keys: %q %q %q", k1, k2, k3)
	}
}

func TestReadWriteAndExpiration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("alfred_workflow_cache", dir)

	key := Key("google", "서울")
	if data, stamp := Read(key, time.Minute); data != nil || !stamp.IsZero() {
		t.Fatalf("expected miss, got %q %v", data, stamp)
	}

	if err := Write(key, []byte(`["서울",["서울 날씨"]]`)); err != nil {
		t.Fatal(err)
	}
	data, stamp := Read(key, time.Minute)
	if string(data) != `["서울",["서울 날씨"]]` || stamp.IsZero() {
		t.Fatalf("unexpected read: %q %v", data, stamp)
	}

	// Overwrite atomically.
	if err := Write(key, []byte(`["서울",["서울역"]]`)); err != nil {
		t.Fatal(err)
	}
	data, _ = Read(key, time.Minute)
	if string(data) != `["서울",["서울역"]]` {
		t.Fatalf("unexpected overwritten read: %q", data)
	}

	// Expire entry.
	old := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(filepath.Join(dir, key+".json"), old, old); err != nil {
		t.Fatal(err)
	}
	if data, stamp := Read(key, time.Minute); data != nil || !stamp.IsZero() {
		t.Fatalf("expected expired miss, got %q %v", data, stamp)
	}
	// maxAge == 0 admits older entries.
	if data, stamp := Read(key, 0); string(data) != `["서울",["서울역"]]` || stamp.IsZero() {
		t.Fatalf("expected hit with maxAge=0, got %q %v", data, stamp)
	}
}

func TestPruneDueAndPrune(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("alfred_workflow_cache", dir)

	if !PruneDue() {
		t.Fatal("expected PruneDue on empty cache dir")
	}

	expiredCache := filepath.Join(dir, "google_expired.json")
	expiredTemp := filepath.Join(dir, ".cache-orphan")
	freshCache := filepath.Join(dir, "google_fresh.json")
	unrelated := filepath.Join(dir, "__latest_release.json")

	for _, p := range []string{expiredCache, expiredTemp, freshCache, unrelated} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-retention - time.Hour)
	for _, p := range []string{expiredCache, expiredTemp, unrelated} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	Prune()

	if PruneDue() {
		t.Fatal("expected PruneDue false right after Prune")
	}
	for _, removed := range []string{expiredCache, expiredTemp} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be pruned, err=%v", removed, err)
		}
	}
	for _, kept := range []string{freshCache, unrelated} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to be kept, err=%v", kept, err)
		}
	}
}
