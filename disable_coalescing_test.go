package httpcache

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2/caddytest"
)

func TestFromAppInheritsDisableCoalescing(t *testing.T) {
	s := &SouinCaddyMiddleware{}
	app := &SouinApp{DefaultCache: DefaultCache{DisableCoalescing: true}}

	if err := s.FromApp(app); err != nil {
		t.Fatalf("FromApp: %v", err)
	}
	if !s.Configuration.DefaultCache.IsCoalescingDisable() {
		t.Error("the global disable_coalescing was not inherited by the handler")
	}
}

func TestFromAppKeepsCoalescingWhenNotDisabled(t *testing.T) {
	s := &SouinCaddyMiddleware{}
	app := &SouinApp{}

	if err := s.FromApp(app); err != nil {
		t.Fatalf("FromApp: %v", err)
	}
	if s.Configuration.DefaultCache.IsCoalescingDisable() {
		t.Error("coalescing was disabled although neither the app nor the handler disabled it")
	}
}

type slowCountingOrigin struct {
	calls atomic.Int64
}

func (o *slowCountingOrigin) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	o.calls.Add(1)
	time.Sleep(200 * time.Millisecond)
	w.Header().Set("Cache-Control", "public, s-maxage=60")
	_, _ = w.Write([]byte("ok"))
}

// concurrentOriginCalls returns how many of n identical concurrent requests reached the upstream.
func concurrentOriginCalls(t *testing.T, caddyfile string) int64 {
	t.Helper()
	origin := &slowCountingOrigin{}
	srv := httptest.NewServer(origin)
	t.Cleanup(srv.Close)

	tester := caddytest.NewTester(t)
	tester.InitServer(fmt.Sprintf(caddyfile, srv.Listener.Addr()), "caddyfile")

	const n = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, err := tester.Client.Get("http://localhost:9080/coalescing")
			if err != nil {
				t.Errorf("request: %v", err)
				return
			}
			_ = res.Body.Close()
		}()
	}
	close(start)
	wg.Wait()

	return origin.calls.Load()
}

func TestGlobalDisableCoalescingTakesEffect(t *testing.T) {
	calls := concurrentOriginCalls(t, `
	{
		admin localhost:2999
		http_port 9080
		cache {
			disable_coalescing
		}
	}
	localhost:9080 {
		route /coalescing {
			cache
			reverse_proxy %s
		}
	}`)

	if calls != 8 {
		t.Errorf("with disable_coalescing, want one upstream call per request (8), got %d", calls)
	}
}

func TestCoalescingIsOnByDefault(t *testing.T) {
	calls := concurrentOriginCalls(t, `
	{
		admin localhost:2999
		http_port 9080
		cache
	}
	localhost:9080 {
		route /coalescing {
			cache
			reverse_proxy %s
		}
	}`)

	if calls != 1 {
		t.Errorf("without disable_coalescing, want the burst coalesced into 1 upstream call, got %d", calls)
	}
}
