// Package testutil agrupa utilidades de prueba reutilizables entre paquetes.
package testutil

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Ptr devuelve un puntero al valor dado.
func Ptr[T any](v T) *T { return &v }

// Base64URL codifica en base64 URL sin padding.
func Base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// EncodeSegment serializa v a JSON y lo codifica como segmento de JWT.
func EncodeSegment(v any) string {
	b, _ := json.Marshal(v)
	return Base64URL(b)
}

// HS256Signature firma msg con HMAC-SHA256 y devuelve la firma en base64 URL.
func HS256Signature(msg, secret string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(msg))
	return Base64URL(h.Sum(nil))
}

// ForgeHS256Token fabrica a mano un token con la cabecera y el payload dados,
// firmado con HMAC-SHA256 y la clave indicada (sirve también para alg falsos).
func ForgeHS256Token(header, claims map[string]any, secret string) string {
	msg := EncodeSegment(header) + "." + EncodeSegment(claims)
	return msg + "." + HS256Signature(msg, secret)
}

// SignRS256 firma un JWT RS256 con la clave y el kid dados.
func SignRS256(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	p, _ := json.Marshal(claims)
	msg := Base64URL(h) + "." + Base64URL(p)
	sum := sha256.Sum256([]byte(msg))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	require.NoError(t, err)
	return msg + "." + Base64URL(sig)
}

// WithURLParams añade parámetros de ruta de chi al request.
func WithURLParams(r *http.Request, kv ...string) *http.Request {
	rc := chi.NewRouteContext()
	for i := 0; i < len(kv); i += 2 {
		rc.URLParams.Add(kv[i], kv[i+1])
	}
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
}

// Within ejecuta f y falla si no termina a tiempo (cota de fallo, no espera fija).
func Within(t *testing.T, timeout time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(timeout):
		assert.Fail(t, "la operación no terminó a tiempo", "timeout=%v", timeout)
	}
}
