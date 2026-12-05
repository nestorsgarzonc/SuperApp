//go:build integration

package integration

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/gateway"
)

// K67: api-gateway + auth (+ Redis de revocación) por el conectores K6 y K7.
// control-de-accesos queda fuera de la sub-estructura: lo sustituye env.stubCA.
func TestK67(t *testing.T) {
	t.Run("K67-01 el gateway carga el JWKS real de auth", func(t *testing.T) {
		env.tapAuth.Reset()
		g := newGateway(t, s3Options())
		require.True(t, g.verifier.Ready(), "el gateway no quedó con llaves cargadas")

		fetched := env.tapAuth.Find(http.MethodGet, "/.well-known/jwks.json")
		require.Len(t, fetched, 1, "el gateway debía pedir el JWKS una vez al arrancar")
		require.Equal(t, http.StatusOK, fetched[0].Status)

		// El kid con el que auth firma está en el JWKS que se publicó por el conector.
		r := call(t, http.MethodGet, env.authDirect+"/.well-known/jwks.json", nil, nil)
		var doc struct {
			Keys []struct{ Kty, Alg, Use, Kid string } `json:"keys"`
		}
		require.NoError(t, json.Unmarshal([]byte(r.Raw), &doc))
		kids := map[string]bool{}
		for _, k := range doc.Keys {
			require.Equal(t, "RSA", k.Kty)
			kids[k.Kid] = true
		}
		access, _ := login(t, g.URL)
		tok, _ := unverified(t, access)
		require.True(t, kids[tok.Header["kid"].(string)], "el kid del token no está en el JWKS")
	})

	t.Run("K67-02 login a través del gateway crea la sesión en auth", func(t *testing.T) {
		g := newGateway(t, s3Options())
		before := countSessions(t, anaID)

		r := call(t, http.MethodPost, g.URL+"/api/v1/auth/login",
			map[string]any{"email": anaEmail, "password": demoPass, "device_name": "K67-02"}, nil)

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		require.NotNil(t, field(r.Body, "user"), "falta user en la respuesta")
		require.NotEmpty(t, field(r.Body, "tokens", "access_token"))
		require.NotEmpty(t, field(r.Body, "tokens", "refresh_token"))
		require.Equal(t, before+1, countSessions(t, anaID), "auth_sessions no tiene la sesión nueva")
	})

	t.Run("K67-03 una ruta pública llega a auth sin cabeceras de identidad", func(t *testing.T) {
		g := newGateway(t, s3Options())
		env.tapAuth.Reset()

		r := call(t, http.MethodPost, g.URL+"/api/v1/auth/login",
			map[string]any{"email": anaEmail, "password": demoPass, "device_name": "K67-03"},
			map[string]string{
				"X-User-ID": luisID, "X-Tenant-ID": losPinos, "X-Gateway-Secret": "spoofed",
				"X-Gateway-Signature": "deadbeef", "X-Gateway-Timestamp": strconv.FormatInt(time.Now().Unix(), 10),
			})

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		recs := env.tapAuth.Find(http.MethodPost, "/api/v1/auth/login")
		require.Len(t, recs, 1)
		for _, h := range []string{"X-User-ID", "X-Tenant-ID", "X-Gateway-Secret", "X-Gateway-Signature", "X-Gateway-Timestamp"} {
			require.Empty(t, recs[0].Header.Get(h), "auth recibió %s", h)
		}
	})

	t.Run("K67-04 un token emitido por auth cruza con la identidad del token", func(t *testing.T) {
		g := newGateway(t, s3Options())
		access, _ := login(t, g.URL)
		env.tapAuth.Reset()

		r := call(t, http.MethodGet, g.URL+"/api/v1/users/me", nil, bearer(access))

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		recs := env.tapAuth.Find(http.MethodGet, "/api/v1/users/me")
		require.Len(t, recs, 1)
		require.Equal(t, anaID, recs[0].Header.Get("X-User-ID"))
		require.Equal(t, "Bearer "+access, recs[0].Header.Get("Authorization"))
	})

	t.Run("K67-05 un token firmado con otra llave no llega a auth", func(t *testing.T) {
		g := newGateway(t, s3Options())
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		forged := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": issuer, "aud": audience, "sub": anaID, "sid": "forged-session",
			"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(),
		})
		forged.Header["kid"] = "forged-kid"
		raw, err := forged.SignedString(key)
		require.NoError(t, err)
		env.tapAuth.Reset()

		r := call(t, http.MethodGet, g.URL+"/api/v1/users/me", nil, bearer(raw))

		require.Equal(t, http.StatusUnauthorized, r.Status, r.Raw)
		require.Equal(t, "AUTH_001", errorCode(r))
		require.LessOrEqual(t, len(env.tapAuth.Find(http.MethodGet, "/.well-known/jwks.json")), 1, "kid desconocido: a lo sumo una recarga")
		require.Empty(t, env.tapAuth.Find(http.MethodGet, "/api/v1/users/me"), "auth no debía recibir la petición")
	})

	t.Run("K67-06 el contexto del conjunto llega firmado y auth lo acepta", func(t *testing.T) {
		g := newGateway(t, s3Options())
		access, _ := login(t, g.URL)
		env.tapAuth.Reset()
		env.stubCA.Reset()

		r := call(t, http.MethodGet, g.URL+"/api/v1/users/me", nil, bearer(access, "X-Complex-ID", losPinos))

		require.Equal(t, http.StatusOK, r.Status, "auth rechazó la firma del gateway: %s", r.Raw)
		recs := env.tapAuth.Find(http.MethodGet, "/api/v1/users/me")
		require.Len(t, recs, 1)
		require.Equal(t, losPinos, recs[0].Header.Get("X-Tenant-ID"))
		require.NotEmpty(t, recs[0].Header.Get("X-Gateway-Timestamp"))
		require.Regexp(t, regexp.MustCompile(`^[0-9a-f]{64}$`), recs[0].Header.Get("X-Gateway-Signature"))
		require.Len(t, env.stubCA.Find(http.MethodGet, "/internal/users/"+anaID+"/complexes/"+losPinos+"/role"), 1)
	})

	// K67-07: la firma que produce el gateway (gateway.SignTenant) contra la
	// ventana de ±60 s de auth. El driver hace de gateway con la hora corrida.
	for _, c := range []struct {
		id     string
		age    time.Duration
		status int
	}{
		{"K67-07a firma de hace 59 s: auth la acepta", 59 * time.Second, http.StatusOK},
		{"K67-07b firma de hace 61 s: auth la rechaza", 61 * time.Second, http.StatusForbidden},
	} {
		t.Run(c.id, func(t *testing.T) {
			g := newGateway(t, s3Options())
			access, _ := login(t, g.URL)
			ts := strconv.FormatInt(time.Now().Add(-c.age).Unix(), 10)

			r := call(t, http.MethodGet, env.authDirect+"/api/v1/users/me", nil, bearer(access,
				"X-Tenant-ID", losPinos, "X-Gateway-Timestamp", ts,
				"X-Gateway-Signature", gateway.SignTenant(tenantSecret, anaID, losPinos, ts)))

			require.Equal(t, c.status, r.Status, r.Raw)
		})
	}

	t.Run("K67-08 tras el logout auth marca la sesión en Redis y el gateway rechaza el token", func(t *testing.T) {
		g := newGateway(t, s3Options())
		access, refresh := login(t, g.URL)
		_, claims := unverified(t, access)
		sid, _ := claims["sid"].(string)
		require.NotEmpty(t, sid)

		r := call(t, http.MethodPost, g.URL+"/api/v1/auth/logout", map[string]any{"refresh_token": refresh}, nil)
		require.Less(t, r.Status, 300, r.Raw)

		ttl, err := env.redis.TTL(context.Background(), revokedPrefix+sid).Result()
		require.NoError(t, err)
		require.Greater(t, ttl, time.Duration(0), "auth no escribió %s%s en Redis", revokedPrefix, sid)
		require.LessOrEqual(t, ttl, 16*time.Minute)

		env.tapAuth.Reset()
		r = call(t, http.MethodGet, g.URL+"/api/v1/users/me", nil, bearer(access))
		require.Equal(t, http.StatusUnauthorized, r.Status, r.Raw)
		require.Equal(t, "AUTH_001", errorCode(r))
		require.Empty(t, env.tapAuth.Find(http.MethodGet, "/api/v1/users/me"), "auth no debía recibir la petición")
	})

	t.Run("K67-09 con Redis inalcanzable el gateway acepta el token revocado (falla abierta)", func(t *testing.T) {
		g := newGateway(t, s3Options())
		access, refresh := login(t, g.URL)
		r := call(t, http.MethodPost, g.URL+"/api/v1/auth/logout", map[string]any{"refresh_token": refresh}, nil)
		require.Less(t, r.Status, 300, r.Raw)
		env.stubCA.Reset()

		env.toxi.setEnabled(t, "redis", false) // conexión gateway → Redis caída
		r = call(t, http.MethodGet, g.URL+"/api/v1/me/memberships", nil, bearer(access))

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		require.Len(t, env.stubCA.Find(http.MethodGet, "/api/v1/me/memberships"), 1)
		require.Contains(t, g.logs.String(), "revocation check unavailable")
	})

	t.Run("K67-10 con auth caído el gateway sigue verificando con las llaves en caché", func(t *testing.T) {
		g := newGateway(t, s3Options())
		access, _ := login(t, g.URL)

		env.toxi.setEnabled(t, "auth", false) // auth inalcanzable (JWKS y reenvío)
		r := call(t, http.MethodGet, g.URL+"/api/v1/me/memberships", nil, bearer(access))
		require.Equal(t, http.StatusOK, r.Status, "con llaves en caché el token debía aceptarse: %s", r.Raw)

		r = call(t, http.MethodPost, g.URL+"/api/v1/auth/login",
			map[string]any{"email": anaEmail, "password": demoPass, "device_name": "K67-10"}, nil)
		require.Equal(t, http.StatusServiceUnavailable, r.Status, r.Raw)
		require.Equal(t, "SYS_005", errorCode(r))
	})
}
