package stub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// JWKSServer simula /.well-known/jwks.json de auth (STUB + SPY): sirve el juego
// de claves o el status que se configure y cuenta las descargas.
type JWKSServer struct {
	*httptest.Server
	Calls  atomic.Int64
	mu     sync.Mutex
	status int
	body   string
}

// NewJWKSServer levanta el servidor publicando keys y lo cierra al terminar la prueba.
func NewJWKSServer(t *testing.T, keys ...map[string]string) *JWKSServer {
	f := &JWKSServer{}
	f.Serve(keys...)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f.Calls.Add(1)
		f.mu.Lock()
		status, body := f.status, f.body
		f.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.Close)
	return f
}

// Serve publica el juego de claves dado con status 200.
func (f *JWKSServer) Serve(keys ...map[string]string) {
	b, _ := json.Marshal(map[string]any{"keys": keys})
	f.Respond(http.StatusOK, string(b))
}

// Respond fija el status y el cuerpo de las siguientes respuestas.
func (f *JWKSServer) Respond(status int, body string) {
	f.mu.Lock()
	f.status, f.body = status, body
	f.mu.Unlock()
}
