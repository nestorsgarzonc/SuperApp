package membership

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"controldeaccesos/internal/directory"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Caso ME-01 · GET /me devuelve las membresías de quien llama.
// Entrada: Usuario autenticado con membresías simuladas
// Debe hacer / esperado: 200 con sus membresías
func TestMeMemberships_ME01(t *testing.T) {
	user, cx := uuid.New(), uuid.New()
	unitName := "A-101"
	testCases := []struct {
		name                string
		dir                 fakeDir
		expectedStatus      int
		expectedName        string
		expectedMemberships int
		expectedRole        string
	}{
		{
			name: "should return 200 with the caller memberships when the user is authenticated",
			dir: fakeDir{memberships: []directory.Membership{
				{ComplexID: cx, ComplexName: "Parques", Role: "RESIDENT", UnitName: &unitName},
			}},
			expectedStatus:      http.StatusOK,
			expectedName:        "Ana",
			expectedMemberships: 1,
			expectedRole:        "RESIDENT",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENV", "production")
			t.Setenv("GATEWAY_SECRET", "gw")
			req := httptest.NewRequest(http.MethodGet, "/api/v1/me/memberships", nil)
			req.Header.Set("X-Gateway-Secret", "gw")
			req.Header.Set("X-User-ID", user.String())
			rec := httptest.NewRecorder()

			router(tc.dir, "").ServeHTTP(rec, req)

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			var body struct {
				Data meResponse `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, user, body.Data.UserID)
			assert.Equal(t, tc.expectedName, body.Data.Name)
			require.Len(t, body.Data.Memberships, tc.expectedMemberships)
			assert.Equal(t, tc.expectedRole, body.Data.Memberships[0].Role)
		})
	}
}

// Caso ME-02 · GET /me exige autenticación.
// Entrada: Petición sin identidad
// Debe hacer / esperado: 401
//
// Caso ME-03 · En desarrollo, sin identidad sigue siendo no autorizado.
// Entrada: ENV development y sin identidad
// Debe hacer / esperado: 401
func TestMeMemberships_ME02_ME03(t *testing.T) {
	testCases := []struct {
		name           string
		env            string
		expectedStatus int
	}{
		{
			name:           "should return 401 when the request has no identity in production",
			env:            "production",
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 401 when the request has no identity in development",
			env:            "development",
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENV", tc.env)
			rec := httptest.NewRecorder()

			router(fakeDir{}, "").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/me/memberships", nil))

			assert.Equal(t, tc.expectedStatus, rec.Code)
		})
	}
}

// Caso ME-04 · El rol interno se reconoce solo con el secreto interno correcto.
// Entrada: Peticiones con y sin secreto interno
// Debe hacer / esperado: Rol interno solo con el secreto correcto
func TestInternalRole_ME04(t *testing.T) {
	user, cx := uuid.New(), uuid.New()
	path := "/internal/users/" + user.String() + "/complexes/" + cx.String() + "/role"

	testCases := []struct {
		name           string
		secret         string
		dir            fakeDir
		path           string
		expectedStatus int
	}{
		{
			name:           "should return 200 when the user is a member and the secret is correct",
			secret:         "s3cret",
			dir:            fakeDir{role: "GUARD", found: true},
			path:           path,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "should return 404 when the user is not a member",
			secret:         "s3cret",
			dir:            fakeDir{},
			path:           path,
			expectedStatus: http.StatusNotFound,
		},
		{
			name:           "should return 401 when the secret is wrong",
			secret:         "bad",
			dir:            fakeDir{role: "GUARD", found: true},
			path:           path,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 401 when the secret header is missing",
			secret:         "",
			dir:            fakeDir{role: "GUARD", found: true},
			path:           path,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 422 when the user id is not a uuid",
			secret:         "s3cret",
			dir:            fakeDir{},
			path:           "/internal/users/x/complexes/" + cx.String() + "/role",
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:           "should return 500 when the directory lookup fails",
			secret:         "s3cret",
			dir:            fakeDir{err: errors.New("db down")},
			path:           path,
			expectedStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.secret != "" {
				req.Header.Set(HeaderInternalSecret, tc.secret)
			}
			rec := httptest.NewRecorder()

			router(tc.dir, "s3cret").ServeHTTP(rec, req)

			assert.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			if tc.expectedStatus == http.StatusOK {
				assert.True(t, json.Valid(rec.Body.Bytes()), rec.Body.String())
			}
		})
	}
}

// Caso ME-05 · Las rutas internas no existen si no hay secreto configurado.
// Entrada: Servidor sin secreto interno
// Debe hacer / esperado: 404 en las rutas internas
func TestInternalRoutes_ME05(t *testing.T) {
	testCases := []struct {
		name           string
		configured     string
		expectedStatus int
	}{
		{
			name:           "should return 404 when no internal secret is configured",
			configured:     "",
			expectedStatus: http.StatusNotFound,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/internal/users/"+uuid.NewString()+"/complexes/"+uuid.NewString()+"/role", nil)
			req.Header.Set(HeaderInternalSecret, "")
			rec := httptest.NewRecorder()

			router(fakeDir{role: "ADMIN", found: true}, tc.configured).ServeHTTP(rec, req)

			assert.Equal(t, tc.expectedStatus, rec.Code, "must fail closed")
		})
	}
}

type fakeDir struct {
	memberships []directory.Membership
	role        string
	found       bool
	err         error
}

func (f fakeDir) ListMemberships(context.Context, uuid.UUID) ([]directory.Membership, error) {
	return f.memberships, f.err
}
func (f fakeDir) GetUserComplexRole(context.Context, uuid.UUID, uuid.UUID) (string, bool, error) {
	return f.role, f.found, f.err
}
func (f fakeDir) GetUserDisplayName(context.Context, uuid.UUID) (string, error) { return "Ana", nil }

func router(dir Directory, internalSecret string) http.Handler {
	r := chi.NewRouter()
	h := NewHandler(dir)
	RegisterInternalRoutes(r, h, internalSecret)
	r.Route("/api/v1", func(r chi.Router) { RegisterRoutes(r, h) })
	return r
}
