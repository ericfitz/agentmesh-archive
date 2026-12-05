package e2ekit

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"

	"github.com/ericfitz/agentmesh/internal/respcheck"
)

// NewLateProxy starts the validating reverse proxy (issue #33, ruling 9) before
// its upstream is known: a server needs the proxy's URL as its issuer before
// it listens. Until setUpstream is called the proxy answers 503. Every
// response is validated against check; a failure goes to add. close stops the
// proxy and waits for in-flight calls.
func NewLateProxy(check *respcheck.Checker, add func(error)) (proxyURL string, setUpstream func(upstream string), closeFn func()) {
	var h atomic.Pointer[http.Handler]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := h.Load()
		if p == nil {
			http.Error(w, "the server is not listening yet", http.StatusServiceUnavailable)
			return
		}
		(*p).ServeHTTP(w, r)
	}))
	set := func(upstream string) {
		u, err := url.Parse(upstream)
		if err != nil {
			panic("e2ekit: upstream " + upstream + ": " + err.Error())
		}
		ph := check.Proxy(u, add)
		h.Store(&ph)
	}
	return srv.URL, set, srv.Close
}

// NewProxy is NewLateProxy for an upstream that is already listening.
func NewProxy(upstream string, check *respcheck.Checker, add func(error)) (proxyURL string, closeFn func()) {
	u, set, c := NewLateProxy(check, add)
	set(upstream)
	return u, c
}
