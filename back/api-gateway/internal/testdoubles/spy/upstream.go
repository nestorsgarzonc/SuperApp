// Package spy contiene dobles que registran cómo se les usó (SPYs).
package spy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Upstream es un microservicio falso que registra la última petición recibida.
type Upstream struct {
	*httptest.Server
	mu   sync.Mutex
	last *http.Request
	hits int
}

// NewUpstream levanta el servidor y lo cierra al terminar la prueba.
func NewUpstream(t *testing.T) *Upstream {
	u := &Upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		u.last, u.hits = r.Clone(r.Context()), u.hits+1
		u.mu.Unlock()
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Access-Control-Allow-Origin", "*") // must be stripped by the gateway
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"data":{}}`))
	}))
	t.Cleanup(u.Close)
	return u
}

// Got devuelve la última petición y cuántas se recibieron.
func (u *Upstream) Got() (*http.Request, int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last, u.hits
}
