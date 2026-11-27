package cors

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Caso CO-01 · El preflight de CORS se responde antes de llegar al router.
// Entrada: Petición OPTIONS con origen
// Debe hacer / esperado: Respuesta de preflight sin llamar al siguiente manejador
func TestCO01_PreflightAnsweredBeforeRouter(t *testing.T) {
	testCases := []struct {
		name                string
		headers             map[string]string
		expectedReached     bool
		expectedStatus      int
		expectedAllowOrigin string
	}{
		{
			name: "should answer the preflight without reaching the router when method is OPTIONS",
			headers: map[string]string{
				"Origin": "https://nestorsgarzonc.github.io", "Access-Control-Request-Method": "POST",
			},
			expectedReached:     false,
			expectedStatus:      http.StatusNoContent,
			expectedAllowOrigin: "*",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, reached := serve(http.MethodOptions, tc.headers)

			assert.Equal(t, tc.expectedReached, reached)
			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedAllowOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
		})
	}
}

// Caso CO-02 · CORS permite cualquier origen pero sin credenciales.
// Entrada: Petición con origen
// Debe hacer / esperado: Cabecera de origen permitido y sin credenciales
func TestCO02_RequestAllowsAnyOriginWithoutCredentials(t *testing.T) {
	testCases := []struct {
		name                string
		headers             map[string]string
		expectedReached     bool
		expectedAllowOrigin string
		expectedCredentials string
	}{
		{
			name:                "should allow any origin without credentials when the request has an Origin",
			headers:             map[string]string{"Origin": "https://anything.example"},
			expectedReached:     true,
			expectedAllowOrigin: "*",
			expectedCredentials: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, reached := serve(http.MethodPost, tc.headers)

			assert.Equal(t, tc.expectedReached, reached)
			assert.Equal(t, tc.expectedAllowOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
			assert.Equal(t, tc.expectedCredentials, rec.Header().Get("Access-Control-Allow-Credentials"), "credentials must not be allowed together with *")
		})
	}
}

// Caso CO-03 · Sin cabecera Origin la respuesta no se modifica.
// Entrada: Petición sin Origin
// Debe hacer / esperado: Sin cabeceras CORS agregadas
func TestCO03_NoOriginUntouched(t *testing.T) {
	testCases := []struct {
		name                string
		headers             map[string]string
		expectedAllowOrigin string
	}{
		{
			name:                "should not add CORS headers when the request has no Origin",
			headers:             nil,
			expectedAllowOrigin: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := serve(http.MethodPost, tc.headers)

			assert.Equal(t, tc.expectedAllowOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
		})
	}
}

func serve(method string, headers map[string]string) (*httptest.ResponseRecorder, bool) {
	reached := false
	h := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(method, "/api/v1/access/qr-codes", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec, reached
}
