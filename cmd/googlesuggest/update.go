package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/inchanS/AlfGoogleSuggestPlus/internal/cache"
)

const (
	updateCommand = "workflow:update"
	devVersion    = "v.test"
	releaseAPI    = "https://api.github.com/repos/inchanS/AlfGoogleSuggestPlus/releases/latest"
	assetName     = "AlfGoogleSuggestPlus.alfredworkflow"
	releaseKey    = "__latest_release"
	bundleID      = "com.inchans.alfgooglesuggestplus"
	maxDownload   = 32 << 20
	maxUnpacked   = 64 << 20
	maxPlist      = 1 << 20
	week          = 7 * 24 * time.Hour
)

func versionParts(s string) ([3]uint64, bool) {
	var result [3]uint64
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != len(result) {
		return result, false
	}
	for i, p := range parts {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return result, false
		}
		result[i] = n
	}
	return result, true
}

func newer(tag, installed string) bool {
	r, ok := versionParts(tag)
	c, valid := versionParts(installed)
	if ok && valid {
		for i := range r {
			if r[i] != c[i] {
				return r[i] > c[i]
			}
		}
	}
	return false
}

func latest(client *http.Client) (string, error) {
	req, err := http.NewRequest(http.MethodGet, releaseAPI, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AlfGoogleSuggestPlus")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub HTTP %d", resp.StatusCode)
	}
	var rel struct {
		Tag        string `json:"tag_name"`
		Draft      bool
		Prerelease bool
		Assets     []struct{ Name string }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", err
	}
	if _, ok := versionParts(rel.Tag); !ok || !strings.HasPrefix(rel.Tag, "v") || rel.Draft || rel.Prerelease {
		return "", errors.New("지원하지 않는 릴리스")
	}
	for _, a := range rel.Assets {
		if a.Name == assetName {
			return rel.Tag, nil
		}
	}
	return "", errors.New("릴리스에 설치 패키지가 없습니다")
}

func checkRelease(client *http.Client) (string, error) {
	tag, err := latest(client)
	if err == nil {
		_ = cache.Write(releaseKey, []byte(tag))
	}
	return tag, err
}

// Claim a due check before spawning. The lock also covers concurrent keystrokes.
func schedule(dir string, start func() error) (tag string) {
	data, checked := cache.Read(releaseKey, 0)
	tag = string(data)
	if time.Since(checked) <= week {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	stamp, err := os.OpenFile(filepath.Join(dir, ".update-attempt"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return
	}
	defer stamp.Close()
	if syscall.Flock(int(stamp.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	info, err := stamp.Stat()
	if err != nil || (info.Size() > 0 && time.Since(info.ModTime()) < 24*time.Hour) {
		return
	}
	if _, err := stamp.WriteAt([]byte("1"), 0); err != nil {
		return
	}
	if err := start(); err != nil {
		_ = stamp.Truncate(0)
	}
	return
}

func startCheck() error { return startBackground("--update", "check") }

func startBackground(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func install(client *http.Client, current string, open func(string) error) (string, error) {
	dir := filepath.Join(cache.Dir(), "updates")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "AlfGoogleSuggestPlus-*.alfredworkflow"))
	for _, path := range old {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(path)
		}
	}
	tag, err := checkRelease(client)
	if err != nil {
		return "", err
	}
	if current == devVersion {
		if tag == "" {
			return "설치할 새 버전이 없습니다.", nil
		}
	} else {
		if _, ok := versionParts(current); !ok {
			return "", errors.New("설치 버전을 확인할 수 없습니다")
		}
		if !newer(tag, current) {
			return "설치할 새 버전이 없습니다.", nil
		}
	}
	resp, err := client.Get("https://github.com/inchanS/AlfGoogleSuggestPlus/releases/download/" + tag + "/" + assetName)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("다운로드 HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp(dir, "AlfGoogleSuggestPlus-*.alfredworkflow")
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxDownload+1))
	if n > maxDownload {
		copyErr = errors.New("설치 패키지가 다운로드 크기 제한을 초과했습니다")
	}
	err = errors.Join(copyErr, f.Close())
	if err == nil {
		err = validatePackage(f.Name(), tag)
	}
	if err == nil {
		err = open(f.Name())
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return tag + " 설치 파일을 열었습니다. Alfred에서 업데이트를 확인하세요.", nil
}

// Reject incomplete downloads and unrelated ZIP files before handing off to Alfred.
func validatePackage(path, tag string) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("설치 패키지를 읽을 수 없습니다: %w", err)
	}
	defer archive.Close()
	seen := make(map[string]bool)
	var total uint64
	for _, entry := range archive.File {
		if seen[entry.Name] || entry.UncompressedSize64 > maxUnpacked-total {
			return errors.New("중복 항목 또는 크기 제한을 초과한 설치 패키지")
		}
		total += entry.UncompressedSize64
		seen[entry.Name] = true
	}
	for _, name := range []string{"info.plist", "googlesuggest"} {
		member, err := archive.Open(name)
		if err != nil {
			return fmt.Errorf("설치 패키지의 %s: %w", name, err)
		}
		err = validateMember(member, name, tag)
		if err = errors.Join(err, member.Close()); err != nil {
			return err
		}
	}
	return nil
}

func validateMember(member io.Reader, name, tag string) error {
	if name == "googlesuggest" {
		n, err := io.Copy(io.Discard, io.LimitReader(member, maxUnpacked+1))
		if err != nil {
			return err
		}
		if n == 0 || n > maxUnpacked {
			return errors.New("실행 파일 크기가 올바르지 않습니다")
		}
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(member, maxPlist+1))
	if err != nil {
		return err
	}
	if len(data) > maxPlist {
		return errors.New("info.plist 크기 제한 초과")
	}
	for key, want := range map[string]string{"bundleid": bundleID, "version": strings.TrimPrefix(tag, "v")} {
		cmd := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-expect", "string", "-o", "-", "-")
		cmd.Stdin = bytes.NewReader(data)
		value, err := cmd.Output()
		if err != nil || strings.TrimSuffix(string(value), "\n") != want {
			return fmt.Errorf("설치 패키지의 %s 값이 올바르지 않습니다", key)
		}
	}
	return nil
}
