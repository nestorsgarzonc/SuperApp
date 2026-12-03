package stub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// RoleServer simula el endpoint interno de roles de control-de-accesos (STUB + SPY):
// responde lo que se configure y registra cada llamada.
type RoleServer struct {
	*httptest.Server
	Calls   atomic.Int64
	Gate    chan struct{} // si no es nil, cada llamada espera a que se cierre
	mu      sync.Mutex
	status  int
	body    string
	lastReq *http.Request
}

// NewRoleServer levanta el servidor y lo cierra al terminar la prueba.
func NewRoleServer(t *testing.T, status int, body string) *RoleServer {
	f := &RoleServer{status: status, body: body}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.Calls.Add(1)
		f.mu.Lock()
		f.lastReq = r.Clone(context.Background())
		status, body, gate := f.status, f.body, f.Gate
		f.mu.Unlock()
		if gate != nil {
			<-gate
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.Close)
	return f
}

// Answer cambia la respuesta de las siguientes llamadas.
func (f *RoleServer) Answer(status int, body string) {
	f.mu.Lock()
	f.status, f.body = status, body
	f.mu.Unlock()
}

// LastRequest devuelve una copia de la última petición recibida.
func (f *RoleServer) LastRequest() *http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastReq
}
