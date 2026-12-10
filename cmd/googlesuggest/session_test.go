package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSessionServeArgsRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  *sessionRequest
	}{
		{"plain", nil},
		{"warmup", &sessionRequest{}},
		{"prefetch", &sessionRequest{Query: "서울 날씨", Prefetch: true, InputStarted: 123456789}},
		{"dash query", &sessionRequest{Query: "-foo --bar", Prefetch: true, InputStarted: 42}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := sessionServeArgs(tc.req)
			if len(args) < 2 || args[0] != "--session" || args[1] != "serve" {
				t.Fatalf("unexpected args: %v", args)
			}
			got, ok := parseServeRequest(args[2:])
			if !ok {
				t.Fatalf("parseServeRequest(%v) failed", args[2:])
			}
			if tc.req == nil {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
				return
			}
			if got == nil || *got != *tc.req {
				t.Fatalf("got %+v, want %+v", got, tc.req)
			}
		})
	}
	if _, ok := parseServeRequest([]string{"unknown"}); ok {
		t.Fatal("accepted invalid serve args")
	}
}

func TestSessionReusesWarmConnectionAndExpires(t *testing.T) {
	peers := make(chan string, 3)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers <- r.RemoteAddr
		q := r.URL.Query().Get("q")
		_ = json.NewEncoder(w).Encode([]any{q, []string{q + "!"}})
	}))
	defer upstream.Close()
	dir, err := os.MkdirTemp("/tmp", "suggest-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "session.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	done := make(chan error, 1)
	idle := make(chan struct{}, 3)
	base := upstream.Client().Transport
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		trace := &httptrace.ClientTrace{PutIdleConn: func(err error) {
			if err == nil {
				idle <- struct{}{}
			}
		}}
		return base.RoundTrip(r.WithContext(httptrace.WithClientTrace(r.Context(), trace)))
	})}
	var mu sync.Mutex
	cached := make(map[string]string)
	onResult := func(q string, body []byte) {
		mu.Lock()
		cached[q] = string(body)
		mu.Unlock()
	}
	go func() {
		done <- runSession(l, client, upstream.URL, 500*time.Millisecond, &sessionRequest{}, onResult)
	}()
	// Wait for initial warmup to reach the idle pool before simulating typing.
	select {
	case <-idle:
	case <-time.After(time.Second):
		t.Fatal("initial warm connection was not ready")
	}
	for _, q := range []string{"서", "서울"} {
		c, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		body, answered, err := roundTripSession(c, sessionRequest{Query: q}, time.Now().Add(time.Second))
		if err != nil || !answered {
			t.Fatal(err, answered)
		}
		want, _ := json.Marshal([]any{q, []string{q + "!"}})
		if string(body) != string(want)+"\n" {
			t.Fatalf("query %q: %s", q, body)
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("session did not exit")
	}
	if len(peers) != 3 {
		t.Fatal("wrong number of upstream requests")
	}
	first := <-peers
	if <-peers != first || <-peers != first {
		t.Fatal("connection was not reused")
	}
	mu.Lock()
	defer mu.Unlock()
	if cached["서"] == "" || cached["서울"] == "" {
		t.Fatalf("expected daemon onResult cache callback, got %v", cached)
	}
}

func TestSessionInitialPrefetchAndCloseBeforeDrain(t *testing.T) {
	release := make(chan struct{})
	started := make(chan string, 2)
	client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query().Get("q")
		started <- q
		<-release
		return reply(200, `["`+q+`",["`+q+` 날씨"]]`)
	})}
	dir, err := os.MkdirTemp("/tmp", "suggest-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "session.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	cached := make(chan string, 1)
	go func() {
		done <- runSession(l, client, endpoint, 120*time.Millisecond, &sessionRequest{
			Query:        "서울",
			Prefetch:     true,
			InputStarted: time.Now().UnixNano(),
		}, func(q string, _ []byte) {
			cached <- q
		})
	}()
	if got := <-started; got != "서울" {
		t.Fatalf("expected initial prefetch for 서울, got %q", got)
	}
	// Let idle expire without resetting it while the initial prefetch is still in flight.
	// The listener must close immediately so subsequent dials fail rather than hang.
	time.Sleep(200 * time.Millisecond)
	c, dialErr := net.DialTimeout("unix", socket, 50*time.Millisecond)
	if dialErr == nil {
		_ = c.Close()
		t.Fatal("listener stayed open during shutdown drain")
	}
	close(release)
	if got := <-cached; got != "서울" {
		t.Fatalf("expected cached callback for 서울, got %q", got)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSessionPrefetchHandoff(t *testing.T) {
	for _, completeFirst := range []bool{true, false} {
		var mu sync.Mutex
		var cached []string
		jobs := sessionLookups{
			jobs: make(map[string]*lookup),
			onResult: func(q string, _ []byte) {
				mu.Lock()
				cached = append(cached, q)
				mu.Unlock()
			},
		}
		started := make(chan string, 4)
		release := make(chan struct{})
		client := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query().Get("q")
			started <- q
			select {
			case <-release:
				return reply(200, q)
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})}
		start := func(q string) *lookup {
			return jobs.request(sessionRequest{Query: q, Prefetch: true, InputStarted: time.Now().UnixNano()}, client, endpoint)
		}
		old := start("서")
		if <-started != "서" {
			t.Fatal("wrong initial lookup")
		}
		current := start("서울")
		if jobs.request(sessionRequest{Query: "earlier", Prefetch: true, InputStarted: 1}, client, endpoint) != nil {
			t.Fatal("late prefetch admitted")
		}
		<-old.done
		if old.body != nil || <-started != "서울" || start("서울") != current {
			t.Fatal("superseded or duplicate prefetch")
		}
		if completeFirst {
			close(release)
			<-current.done
		}
		joined := jobs.request(sessionRequest{Query: "서울"}, client, endpoint)
		if !completeFirst {
			start("서울역") // A rerun already waiting for 서울 keeps its reply.
			close(release)
		}
		<-joined.done
		jobs.active.Wait()
		if joined != current || string(joined.body) != "서울" {
			t.Fatal("rerun did not receive its prefetched response")
		}
		mu.Lock()
		found := false
		for _, q := range cached {
			if q == "서울" {
				found = true
				break
			}
		}
		mu.Unlock()
		if !found {
			t.Fatal("completed prefetch was not passed to onResult")
		}
	}
}

func TestUnresponsiveSessionRespectsBudget(t *testing.T) {
	t.Setenv("alfred_workflow_cache", t.TempDir())
	dir := sessionDir()
	if err := privateSessionDir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, sessionSocketName))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// The listener accepts queued connections but never supplies a response.
	start := time.Now()
	if _, err := sessionFetch(""); err != nil || time.Since(start) > 500*time.Millisecond {
		t.Fatal("warmup waited for the worker", err)
	}
	start = time.Now()
	if _, err := sessionFetch("slow"); err == nil || time.Since(start) > requestTimeout+400*time.Millisecond {
		t.Fatal("socket and fallback exceeded the shared deadline", time.Since(start), err)
	}
}
