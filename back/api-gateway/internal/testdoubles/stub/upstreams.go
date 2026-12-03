package stub

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// SlowServer tarda delay en responder (o hasta que el llamador se vaya).
func SlowServer(t *testing.T, delay time.Duration) *httptest.Server {
	return serve(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
		}
	})
}

// HangingServer cierra received al recibir la petición y no responde.
func HangingServer(t *testing.T, received chan<- struct{}) *httptest.Server {
	return serve(t, func(_ http.ResponseWriter, r *http.Request) {
		close(received)
		<-r.Context().Done()
	})
}

// EchoServer devuelve en cabeceras X-Seen-* lo que recibió e intenta imponer
// su propio request id y CORS.
func EchoServer(t *testing.T) *httptest.Server {
	return serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "del-servicio")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("X-Seen-Origin", r.Header.Get("Origin"))
		w.Header().Set("X-Seen-XFF", r.Header.Get("X-Forwarded-For"))
		w.Header().Set("X-Seen-Real", r.Header.Get("X-Real-Ip"))
		w.Header().Set("X-Seen-Proto", r.Header.Get("X-Forwarded-Proto"))
	})
}

// SSEServer envía un evento y queda abierto hasta que termine la prueba.
func SSEServer(t *testing.T, event string) *httptest.Server {
	release := make(chan struct{})
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(event))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) })
	return srv
}

// StatusServer responde siempre con el status, content type y cuerpo dados.
func StatusServer(t *testing.T, status int, contentType, body string) *httptest.Server {
	return serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}
