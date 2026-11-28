package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const requestTimeout = 1500 * time.Millisecond
const sessionIdle = 10 * time.Second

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

func sessionPrefetch(query string) {
	_, _ = requestSession(sessionRequest{Query: query, Prefetch: true, InputStarted: inputStarted})
}

func sessionFetch(query string) ([]byte, error) {
	return requestSession(sessionRequest{Query: query})
}

func requestSession(req sessionRequest) ([]byte, error) {
	deadline := time.Now().Add(requestTimeout)
	oneWay := req.Query == "" || req.Prefetch
	if oneWay {
		deadline = time.Now().Add(15 * time.Millisecond)
	}
	dialer := net.Dialer{Deadline: deadline}
	dir := sessionDir()
	socket := filepath.Join(dir, "session-v3.sock")
	// A cold or unavailable worker must not hold up the direct search row.
	startBudget := 150 * time.Millisecond
	if oneWay {
		startBudget = 15 * time.Millisecond
	}
	var conn net.Conn
	err := privateSessionDir(dir)
	if err == nil {
		conn, err = dialer.Dial("unix", socket)
		if err != nil {
			conn, err = startSession(socket, startBudget, dialer)
		}
	}
	if err == nil {
		defer conn.Close()
		conn.SetDeadline(deadline)
		var body []byte
		if err := json.NewEncoder(conn).Encode(req); err == nil {
			if oneWay {
				return nil, nil
			}
			if err := json.NewDecoder(conn).Decode(&body); err == nil {
				// A nil body acknowledges warmup or an upstream failure.
				if req.Query != "" && body == nil {
					return nil, errors.New("no suggestion response")
				}
				return body, nil
			}
		}
	}
	if req.Query == "" || req.Prefetch {
		return nil, nil
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return fetchContext(ctx, http.DefaultClient, endpoint, req.Query)
}

func startSession(socket string, budget time.Duration, dialer net.Dialer) (net.Conn, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "--session", "serve")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_ = cmd.Process.Release()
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

func privateSessionDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return errors.New("invalid session directory")
	}
	return nil
}

func serveSession() error {
	dir := sessionDir()
	if err := privateSessionDir(dir); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "session-v3.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	socket := filepath.Join(dir, "session-v3.sock")
	// A killed worker can leave a stale socket. Only the lock owner may replace it.
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	client := &http.Client{Timeout: requestTimeout}
	defer client.CloseIdleConnections()
	return runSession(listener, client, endpoint, sessionIdle)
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
			job.body, _ = fetchContext(ctx, client, url, req.Query)
			s.mu.Lock()
			if s.preview != req.Query && s.jobs[req.Query] == job {
				delete(s.jobs, req.Query)
			}
			close(job.done)
			s.mu.Unlock()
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

func runSession(listener *net.UnixListener, client *http.Client, url string, idle time.Duration) error {
	var warm sync.Once
	jobs := sessionLookups{jobs: make(map[string]*lookup)}
	defer jobs.active.Wait()
	var active sync.WaitGroup
	defer active.Wait()
	for {
		listener.SetDeadline(time.Now().Add(idle))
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
			conn.SetDeadline(time.Now().Add(requestTimeout + 250*time.Millisecond))
			var req sessionRequest
			if json.NewDecoder(conn).Decode(&req) != nil {
				return
			}
			if req.Query == "" {
				_ = json.NewEncoder(conn).Encode(nil)
				warm.Do(func() { _, _ = fetch(client, url, "") })
				return
			}
			job := jobs.request(req, client, url)
			if !req.Prefetch {
				<-job.done
				_ = json.NewEncoder(conn).Encode(job.body)
			}
		}()
	}
}
