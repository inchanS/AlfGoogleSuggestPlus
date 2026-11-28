package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionReusesWarmConnectionAndExpires(t *testing.T) {
	peers := make(chan string, 3)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peers <- r.RemoteAddr
		q := r.URL.Query().Get("q")
		json.NewEncoder(w).Encode([]any{q, []string{q + "!"}})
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
	go func() { done <- runSession(l, client, upstream.URL, 500*time.Millisecond) }()
	for _, q := range []string{"", "서", "서울"} {
		c, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(time.Second))
		var body []byte
		err = json.NewEncoder(c).Encode(sessionRequest{Query: q})
		if err == nil {
			err = json.NewDecoder(c).Decode(&body)
		}
		c.Close()
		if err != nil {
			t.Fatal(err)
		}
		if q == "" {
			// Wait for the warm response to reach the idle pool before simulating typing.
			select {
			case <-idle:
			case <-time.After(time.Second):
				t.Fatal("warm connection was not ready")
			}
		} else {
			want, _ := json.Marshal([]any{q, []string{q + "!"}})
			if string(body) != string(want)+"\n" {
				t.Fatalf("query %q: %s", q, body)
			}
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
}

func TestSessionPrefetchHandoff(t *testing.T) {
	for _, completeFirst := range []bool{true, false} {
		jobs := sessionLookups{jobs: make(map[string]*lookup)}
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
	}
}

func TestUnresponsiveSessionRespectsBudget(t *testing.T) {
	t.Setenv("alfred_workflow_cache", t.TempDir())
	dir := sessionDir()
	if err := privateSessionDir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "session-v3.sock"))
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
