package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/inchanS/AlfGoogleSuggestPlus/internal/cache"
)

const (
	requestTimeout    = 1500 * time.Millisecond
	sessionIdle       = 2 * time.Minute
	sessionSocketName = "session-v4.sock"
	sessionLockName   = "session-v4.lock"
)

// macOS limits Unix socket paths to 103 bytes. Alfred's cache path can be longer.
func sessionDir() string {
	key := sha256.Sum256([]byte(os.Getenv("alfred_workflow_cache")))
	return fmt.Sprintf("/tmp/alfgooglesuggest-%d-%x", os.Getuid(), key[:8])
}

// Capture input order before cache reads and worker startup can delay dispatch.
var inputStarted = time.Now().UnixNano()

type sessionRequest struct {
	InputStarted int64
	Query        string
	Prefetch     bool
}

func sessionServeArgs(initial *sessionRequest) []string {
	if initial == nil {
		return []string{"--session", "serve"}
	}
	if initial.Query == "" {
		return []string{"--session", "serve", "warmup"}
	}
	if initial.Prefetch {
		return []string{"--session", "serve", "prefetch", strconv.FormatInt(initial.InputStarted, 10), initial.Query}
	}
	return []string{"--session", "serve"}
}

func parseServeRequest(args []string) (*sessionRequest, bool) {
	switch len(args) {
	case 0:
		return nil, true
	case 1:
		if args[0] == "warmup" {
			return &sessionRequest{}, true
		}
	case 3:
		if args[0] == "prefetch" {
			started, err := strconv.ParseInt(args[1], 10, 64)
			if err != nil {
				return nil, false
			}
			return &sessionRequest{InputStarted: started, Query: args[2], Prefetch: true}, true
		}
	}
	return nil, false
}

func sessionPrefetch(query string) {
	_, _ = requestSession(sessionRequest{Query: query, Prefetch: true, InputStarted: inputStarted})
}

func sessionFetch(query string) ([]byte, error) {
	return requestSession(sessionRequest{Query: query})
}

func newSessionHTTPClient() *http.Client {
	base, ok := http.DefaultTransport.(*http.Transport)
	var transport *http.Transport
	if ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{ForceAttemptHTTP2: true}
	}
	transport.IdleConnTimeout = sessionIdle
	transport.TLSClientConfig = &tls.Config{
		ClientSessionCache: tls.NewLRUClientSessionCache(4),
	}
	return &http.Client{Timeout: requestTimeout, Transport: transport}
}

func requestSession(req sessionRequest) ([]byte, error) {
	deadline := time.Now().Add(requestTimeout)
	oneWay := req.Query == "" || req.Prefetch
	if oneWay {
		deadline = time.Now().Add(15 * time.Millisecond)
	}
	dialer := net.Dialer{Deadline: deadline}
	dir := sessionDir()
	socket := filepath.Join(dir, sessionSocketName)
	if err := privateSessionDir(dir); err == nil {
		conn, dialErr := dialer.Dial("unix", socket)
		if oneWay {
			if dialErr == nil {
				defer conn.Close()
				_ = conn.SetDeadline(deadline)
				_ = json.NewEncoder(conn).Encode(req)
				return nil, nil
			}
			// Cold start: hand off warmup/prefetch via CLI args and return immediately.
			_ = launchSession(sessionServeArgs(&req))
			return nil, nil
		}
		if dialErr != nil {
			conn, dialErr = startSession(socket, 150*time.Millisecond, dialer)
		}
		if dialErr == nil {
			body, answered, readErr := roundTripSession(conn, req, deadline)
			if answered {
				return body, readErr
			}
			// Daemon may have closed mid-shutdown; try restarting once if budget permits.
			if time.Now().Before(deadline.Add(-150 * time.Millisecond)) {
				if retryConn, retryErr := startSession(socket, 150*time.Millisecond, dialer); retryErr == nil {
					if body, answered, readErr = roundTripSession(retryConn, req, deadline); answered {
						return body, readErr
					}
				}
			}
		}
	}
	if oneWay {
		return nil, nil
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return fetchContext(ctx, http.DefaultClient, endpoint, req.Query)
}

func roundTripSession(conn net.Conn, req sessionRequest, deadline time.Time) ([]byte, bool, error) {
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return nil, false, err
	}
	var status [1]byte
	if _, err := io.ReadFull(conn, status[:]); err != nil {
		return nil, false, err
	}
	if status[0] == '0' {
		if req.Query != "" {
			return nil, true, errors.New("no suggestion response")
		}
		return nil, true, nil
	}
	if status[0] != '1' {
		return nil, false, errors.New("invalid session response")
	}
	body, err := io.ReadAll(io.LimitReader(conn, maxResponse+1))
	if err != nil {
		return nil, false, err
	}
	if len(body) > maxResponse {
		return nil, true, errors.New("suggestion response too large")
	}
	return body, true, nil
}

func launchSession(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func startSession(socket string, budget time.Duration, dialer net.Dialer) (net.Conn, error) {
	if err := launchSession(sessionServeArgs(nil)); err != nil {
		return nil, err
	}
	// Simultaneous launches elect one listener under the file lock.
	until := time.Now().Add(budget)
	for {
		conn, err := dialer.Dial("unix", socket)
		if err == nil || time.Now().After(until) || time.Now().After(dialer.Deadline) {
			return conn, err
		}
		time.Sleep(3 * time.Millisecond)
	}
}

func forwardSession(socket string, req sessionRequest) {
	until := time.Now().Add(500 * time.Millisecond)
	for {
		conn, err := net.DialTimeout("unix", socket, 50*time.Millisecond)
		if err == nil {
			_ = conn.SetDeadline(time.Now().Add(100 * time.Millisecond))
			_ = json.NewEncoder(conn).Encode(req)
			_ = conn.Close()
			return
		}
		if time.Now().After(until) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func privateSessionDir(dir string) error {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		if mkErr := os.Mkdir(dir, 0o700); mkErr != nil && !os.IsExist(mkErr) {
			return mkErr
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return errors.New("invalid session directory")
	}
	return nil
}

func serveSession(initial *sessionRequest) error {
	dir := sessionDir()
	if err := privateSessionDir(dir); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, sessionLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	socket := filepath.Join(dir, sessionSocketName)
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if initial != nil {
			forwardSession(socket, *initial)
		}
		return nil
	}
	// A killed worker can leave a stale socket. Only the lock owner may replace it.
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	client := newSessionHTTPClient()
	defer client.CloseIdleConnections()

	var maintenance sync.WaitGroup
	defer maintenance.Wait()
	if cache.PruneDue() {
		maintenance.Add(1)
		go func() {
			defer maintenance.Done()
			cache.Prune()
		}()
	}

	onResult := func(query string, body []byte) {
		if _, err := decodeSuggestions(body, query); err == nil {
			_ = cache.Write(cache.Key("google", query), body)
		}
	}
	return runSession(listener, client, endpoint, sessionIdle, initial, onResult)
}

// Keep the latest speculative result until Alfred asks for it. A rerun that
// has joined a request keeps its own reply even if another query arrives.
type lookup struct {
	done    chan struct{}
	body    []byte
	started time.Time
	cancel  context.CancelFunc
}

type sessionLookups struct {
	mu          sync.Mutex
	jobs        map[string]*lookup
	latestInput int64
	preview     string
	active      sync.WaitGroup
	onResult    func(query string, body []byte)
}

func (s *sessionLookups) request(req sessionRequest, client *http.Client, url string) *lookup {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.Prefetch {
		if req.InputStarted < s.latestInput {
			return nil
		}
		s.latestInput = req.InputStarted
	}
	if req.Prefetch && s.preview != "" && (s.preview != req.Query || time.Since(s.jobs[s.preview].started) > suggestionMaxAge) {
		old := s.jobs[s.preview]
		old.cancel()
		delete(s.jobs, s.preview)
		s.preview = ""
	}
	job := s.jobs[req.Query]
	if job == nil {
		ctx, cancel := context.WithCancel(context.Background())
		job = &lookup{done: make(chan struct{}), cancel: cancel, started: time.Now()}
		s.jobs[req.Query] = job
		if req.Prefetch {
			s.preview = req.Query
		}
		s.active.Add(1)
		go func() {
			defer s.active.Done()
			defer cancel()
			body, _ := fetchContext(ctx, client, url, req.Query)
			job.body = body
			s.mu.Lock()
			if s.preview != req.Query && s.jobs[req.Query] == job {
				delete(s.jobs, req.Query)
			}
			close(job.done)
			s.mu.Unlock()
			if len(body) > 0 && s.onResult != nil {
				s.onResult(req.Query, body)
			}
		}()
	}
	if !req.Prefetch && s.preview == req.Query {
		s.preview = ""
		select {
		case <-job.done:
			delete(s.jobs, req.Query)
		default:
		}
	}
	return job
}

func writeSessionResponse(conn net.Conn, body []byte) {
	if len(body) == 0 {
		_, _ = conn.Write([]byte{'0'})
		return
	}
	buf := make([]byte, 1+len(body))
	buf[0] = '1'
	copy(buf[1:], body)
	_, _ = conn.Write(buf)
}

func runSession(listener *net.UnixListener, client *http.Client, url string, idle time.Duration, initial *sessionRequest, onResult func(string, []byte)) error {
	var warm sync.Once
	jobs := sessionLookups{jobs: make(map[string]*lookup), onResult: onResult}
	// Close the listener before waiting on in-flight work so new clients
	// never stall in a dead listen backlog during shutdown.
	var closeOnce sync.Once
	closeListener := func() { closeOnce.Do(func() { _ = listener.Close() }) }
	defer jobs.active.Wait()
	var active sync.WaitGroup
	defer active.Wait()
	defer closeListener()

	if initial != nil {
		if initial.Query == "" {
			active.Add(1)
			go func() {
				defer active.Done()
				warm.Do(func() { _, _ = fetch(client, url, "") })
			}()
		} else if initial.Prefetch {
			jobs.request(*initial, client, url)
		}
	}

	for {
		_ = listener.SetDeadline(time.Now().Add(idle))
		conn, err := listener.AcceptUnix()
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return nil
			}
			return err
		}
		active.Add(1)
		go func() {
			defer active.Done()
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(requestTimeout + 250*time.Millisecond))
			var req sessionRequest
			if json.NewDecoder(conn).Decode(&req) != nil {
				return
			}
			if req.Query == "" {
				writeSessionResponse(conn, nil)
				warm.Do(func() { _, _ = fetch(client, url, "") })
				return
			}
			job := jobs.request(req, client, url)
			if !req.Prefetch {
				<-job.done
				writeSessionResponse(conn, job.body)
			}
		}()
	}
}
