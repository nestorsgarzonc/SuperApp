//go:build integration

package integration

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// S2: api-gateway + control-de-accesos por el conector K2. auth queda fuera de
// la sub-estructura y se usa real solo para obtener tokens.
func TestS2(t *testing.T) {
	roleLookup := "/internal/users/" + anaID + "/complexes/" + losPinos + "/role"
	qr := "/api/v1/access/qr-system"

	t.Run("S2-01 una ruta de CA cruza con la identidad de confianza", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		r := call(t, http.MethodGet, g.URL+"/api/v1/me/memberships", nil, bearer(access))

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		require.Equal(t, anaID, field(r.Body, "data", "user_id"))
		recs := env.tapCA.Find(http.MethodGet, "/api/v1/me/memberships")
		require.Len(t, recs, 1)
		require.Equal(t, caGatewaySecret, recs[0].Header.Get("X-Gateway-Secret"))
		require.Equal(t, anaID, recs[0].Header.Get("X-User-ID"))
		require.Empty(t, env.tapCA.Find(http.MethodGet, "/internal/*"), "sin X-Complex-ID no se consulta el rol")
	})

	t.Run("S2-02 con conjunto, el gateway consulta el rol y lo reenvía", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", losPinos))

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		lookups := env.tapCA.Find(http.MethodGet, roleLookup)
		require.Len(t, lookups, 1)
		require.Equal(t, internalSecret, lookups[0].Header.Get("X-Internal-Secret"))
		require.Equal(t, http.StatusOK, lookups[0].Status)
		recs := env.tapCA.Find(http.MethodGet, qr)
		require.Len(t, recs, 1)
		require.Equal(t, "RESIDENT", recs[0].Header.Get("X-Complex-Role"))
		require.Equal(t, losPinos, recs[0].Header.Get("X-Complex-ID"))
	})

	t.Run("S2-03 el rol y el usuario que manda el cliente se reemplazan", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access,
			"X-Complex-ID", losPinos, "X-Complex-Role", "ADMIN", "X-User-ID", luisID))

		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		recs := env.tapCA.Find(http.MethodGet, qr)
		require.Len(t, recs, 1)
		require.Equal(t, "RESIDENT", recs[0].Header.Get("X-Complex-Role"))
		require.Equal(t, anaID, recs[0].Header.Get("X-User-ID"))
	})

	t.Run("S2-04 conjunto ajeno: 403 y CA no recibe la petición de negocio", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", altoBosque))

		require.Equal(t, http.StatusForbidden, r.Status, r.Raw)
		require.Equal(t, "PERM_003", errorCode(r))
		lookups := env.tapCA.Find(http.MethodGet, "/internal/users/"+anaID+"/complexes/"+altoBosque+"/role")
		require.Len(t, lookups, 1)
		require.Equal(t, http.StatusNotFound, lookups[0].Status)
		require.Empty(t, env.tapCA.Find(http.MethodGet, qr))
	})

	t.Run("S2-05 secreto interno incorrecto: 503 (falla cerrada), nunca 403", func(t *testing.T) {
		o := s4Options()
		o.internalSecret = randomSecret(16) // distinto al de control-de-accesos
		g := newGateway(t, o)
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", losPinos))

		require.Equal(t, http.StatusServiceUnavailable, r.Status, r.Raw)
		require.Equal(t, "SYS_005", errorCode(r))
		lookups := env.tapCA.Find(http.MethodGet, roleLookup)
		require.Len(t, lookups, 1)
		require.Equal(t, http.StatusUnauthorized, lookups[0].Status)
		require.Empty(t, env.tapCA.Find(http.MethodGet, qr))
	})

	t.Run("S2-06 la segunda petición usa el rol en caché", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		for i := 0; i < 2; i++ {
			r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", losPinos))
			require.Equal(t, http.StatusOK, r.Status, r.Raw)
		}
		require.Len(t, env.tapCA.Find(http.MethodGet, roleLookup), 1)
		require.Len(t, env.tapCA.Find(http.MethodGet, qr), 2)
	})

	// S2-07 (contrato por ambos lados) está en contract_test.go.

	t.Run("S2-08 CA no responde a la consulta del rol: 503 a los 3 s", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.tapCA.Reset()
		env.toxi.addLatency(t, "ca", 10_000)

		started := time.Now()
		r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", losPinos))
		elapsed := time.Since(started)

		require.Equal(t, http.StatusServiceUnavailable, r.Status, r.Raw)
		require.Equal(t, "SYS_005", errorCode(r))
		require.GreaterOrEqual(t, elapsed, 2500*time.Millisecond)
		require.Less(t, elapsed, 8*time.Second, "el gateway debía cortar la consulta del rol a los 3 s")
		require.Empty(t, env.tapCA.Find(http.MethodGet, qr), "sin rol no se reenvía")
	})

	t.Run("S2-09 CA no responde al reenvío: 504 al vencer el tiempo", func(t *testing.T) {
		o := s4Options()
		o.upstreamTimeout = 2 * time.Second
		g := newGateway(t, o)
		access, _ := login(t, g.URL)
		r := call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", losPinos)) // deja el rol en caché
		require.Equal(t, http.StatusOK, r.Status, r.Raw)
		env.toxi.addLatency(t, "ca", 10_000)

		started := time.Now()
		r = call(t, http.MethodGet, g.URL+qr, nil, bearer(access, "X-Complex-ID", losPinos))
		elapsed := time.Since(started)

		require.Equal(t, http.StatusGatewayTimeout, r.Status, r.Raw)
		require.Equal(t, "SYS_005", errorCode(r))
		require.GreaterOrEqual(t, elapsed, 1500*time.Millisecond)
		require.Less(t, elapsed, 6*time.Second)
	})

	t.Run("S2-10 conexión con CA caída: 503", func(t *testing.T) {
		g := newGateway(t, s4Options())
		access, _ := login(t, g.URL)
		env.toxi.setEnabled(t, "ca", false)

		r := call(t, http.MethodGet, g.URL+"/api/v1/me/memberships", nil, bearer(access))

		require.Equal(t, http.StatusServiceUnavailable, r.Status, r.Raw)
		require.Equal(t, "SYS_005", errorCode(r))
	})

	t.Run("S2-11 X-Gateway-Secret incorrecto: CA responde 401 y el gateway lo devuelve tal cual", func(t *testing.T) {
		o := s4Options()
		o.caSecret = randomSecret(16) // distinto al GATEWAY_SECRET de control-de-accesos
		g := newGateway(t, o)
		access, _ := login(t, g.URL)
		env.tapCA.Reset()

		r := call(t, http.MethodGet, g.URL+"/api/v1/me/memberships", nil, bearer(access))

		require.Equal(t, http.StatusUnauthorized, r.Status, r.Raw)
		require.Equal(t, "AUTH_001", errorCode(r))
		recs := env.tapCA.Find(http.MethodGet, "/api/v1/me/memberships")
		require.Len(t, recs, 1)
		require.Equal(t, http.StatusUnauthorized, recs[0].Status)
	})
}
