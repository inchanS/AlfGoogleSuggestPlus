package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/inchanS/AlfGoogleSuggestPlus/internal/cache"
)

func TestWeeklyCheck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("alfred_workflow_cache", dir)
	var calls atomic.Int32
	start := func() error { calls.Add(1); return nil }
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); schedule(dir, start) }()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate check", calls.Load())
	}
	old := time.Now().Add(-8 * 24 * time.Hour)
	age := func(name string) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	age(".update-attempt")
	if err := cache.Write(releaseKey, []byte("v1.1.0")); err != nil {
		t.Fatal(err)
	}
	schedule(dir, start)
	if calls.Load() != 1 {
		t.Fatal("fresh release checked again")
	}
	age(releaseKey + ".json")
	schedule(dir, func() error { return errors.New("spawn failed") })
	schedule(dir, start)
	if calls.Load() != 2 {
		t.Fatal("weekly check did not restart")
	}
}

func TestReleaseInstall(t *testing.T) {
	var packageBody bytes.Buffer
	writer := zip.NewWriter(&packageBody)
	for _, name := range []string{"info.plist", "googlesuggest"} {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		body := "fixture"
		if name == "info.plist" {
			body = `<plist version="1.0"><dict><key>bundleid</key><string>com.inchans.alfgooglesuggestplus</string><key>version</key><string>1.10.0</string></dict></plist>`
		}
		if _, err = member.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, tag string
		status    int
		asset     string
		downloads int
		wantErr   bool
	}{
		{"upgrade", "v1.10.0", 200, assetName, 1, false},
		{"equal", "v1.9.0", 200, assetName, 0, false},
		{"older", "v1.8.0", 200, assetName, 0, false},
		{"bad tag", "v1.10.0-beta", 200, assetName, 0, true},
		{"missing asset", "v1.10.0", 200, "source.zip", 0, true},
		{"no releases", "", 404, "", 0, false},
		{"API unavailable", "", 503, "", 0, true},
		{"large download", "v1.10.0", 200, assetName, 1, true},
		{"large manifest", "v1.10.0", 200, assetName, 1, true},
		{"broken download", "v1.10.0", 200, assetName, 1, true},
		{"invalid archive", "v1.10.0", 200, assetName, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("alfred_workflow_cache", t.TempDir())
			t.Setenv("TMPDIR", t.TempDir())
			updates := filepath.Join(cache.Dir(), "updates")
			if err := os.MkdirAll(updates, 0700); err != nil {
				t.Fatal(err)
			}
			oldPackage := filepath.Join(updates, "AlfGoogleSuggestPlus-old.alfredworkflow")
			if err := os.WriteFile(oldPackage, nil, 0600); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-25 * time.Hour)
			if err := os.Chtimes(oldPackage, old, old); err != nil {
				t.Fatal(err)
			}
			downloads := 0
			client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == releaseAPI {
					return reply(tc.status, fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q}]}`, tc.tag, tc.asset))
				}
				if r.URL.String() != "https://github.com/inchanS/AlfGoogleSuggestPlus/releases/download/"+tc.tag+"/"+assetName {
					t.Fatal(r.URL)
				}
				downloads++
				if tc.name == "large download" {
					resp, _ := reply(200, "")
					file, err := os.Open("/dev/zero")
					if err != nil {
						t.Fatal(err)
					}
					resp.Body = file
					return resp, nil
				}
				if tc.name == "large manifest" {
					var body bytes.Buffer
					z := zip.NewWriter(&body)
					w, err := z.Create("info.plist")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = w.Write([]byte(strings.Repeat(" ", maxPlist+1))); err != nil {
						t.Fatal(err)
					}
					if err = z.Close(); err != nil {
						t.Fatal(err)
					}
					return reply(200, body.String())
				}
				if tc.name == "broken download" {
					return reply(503, "failed")
				}
				if tc.name == "invalid archive" {
					return reply(200, "<html>Temporary error</html>")
				}
				return reply(200, packageBody.String())
			})}
			opened := false
			_, err := install(client, "1.9.0", func(p string) error {
				opened = true
				b, err := os.ReadFile(p)
				if !bytes.Equal(b, packageBody.Bytes()) {
					t.Fatal("incomplete download")
				}
				return err
			})
			if _, statErr := os.Stat(oldPackage); !os.IsNotExist(statErr) {
				t.Fatal("old installer retained", statErr)
			}
			files, readErr := os.ReadDir(updates)
			if readErr != nil || (opened && len(files) != 1) || (!opened && len(files) != 0) {
				t.Fatal("unexpected installer files", files, readErr)
			}
			if (err != nil) != tc.wantErr || downloads != tc.downloads || opened != (tc.downloads == 1 && !tc.wantErr) {
				t.Fatalf("downloads=%d opened=%v err=%v", downloads, opened, err)
			}
		})
	}
}

func TestPackageIdentity(t *testing.T) {
	for _, tc := range []struct{ id, version string }{{"another.workflow", "1.2.3"}, {bundleID, "1.2.2"}} {
		body := fmt.Sprintf("<plist><dict><key>bundleid</key><string>%s</string><key>version</key><string>%s</string></dict></plist>", tc.id, tc.version)
		if validateMember(bytes.NewBufferString(body), "info.plist", "v1.2.3") == nil {
			t.Fatal(tc)
		}
	}
}

func TestDevVersionManualUpdate(t *testing.T) {
	if newer("v1.10.0", devVersion) {
		t.Fatal("dev version should not trigger automatic update banner")
	}
	var packageBody bytes.Buffer
	writer := zip.NewWriter(&packageBody)
	for _, name := range []string{"info.plist", "googlesuggest"} {
		member, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		body := "fixture"
		if name == "info.plist" {
			body = `<plist version="1.0"><dict><key>bundleid</key><string>com.inchans.alfgooglesuggestplus</string><key>version</key><string>1.10.0</string></dict></plist>`
		}
		if _, err = member.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		current string
		status  int
		opened  bool
		wantErr bool
	}{
		{"dev installs latest", devVersion, 200, true, false},
		{"dev without releases", devVersion, 404, false, false},
		{"invalid installed version", "bad", 200, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("alfred_workflow_cache", t.TempDir())
			client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == releaseAPI {
					if tc.status == 404 {
						return reply(404, `{}`)
					}
					return reply(200, fmt.Sprintf(`{"tag_name":"v1.10.0","assets":[{"name":%q}]}`, assetName))
				}
				return reply(200, packageBody.String())
			})}
			opened := false
			_, err := install(client, tc.current, func(string) error {
				opened = true
				return nil
			})
			if (err != nil) != tc.wantErr || opened != tc.opened {
				t.Fatalf("opened=%v err=%v", opened, err)
			}
		})
	}
}
