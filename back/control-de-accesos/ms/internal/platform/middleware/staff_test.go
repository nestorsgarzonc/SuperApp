package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// Caso MW-E5 · RequireStaff tabla
// Técnica: Tabla de decisión.
// Entrada: —
// Debe hacer / esperado: —
func TestRequireStaffMiddleware_MWE5(t *testing.T) {
	user, complex1, complex2 := uuid.New(), uuid.New(), uuid.New()
	checker := fakeStaff{staff: map[string]bool{
		user.String() + "|" + complex1.String() + "|GUARD": true,
	}}

	testCases := []struct {
		name           string
		role           string
		complex        uuid.UUID
		checker        fakeStaff
		expectedStatus int
	}{
		{
			name:           "should run the handler when the user is a guard of this complex",
			role:           "GUARD",
			complex:        complex1,
			checker:        checker,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "should return 403 when the guard claim is for a complex the user does not staff",
			role:           "GUARD",
			complex:        complex2,
			checker:        checker,
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "should return 403 when the role claim is not allowed",
			role:           "RESIDENT",
			complex:        complex1,
			checker:        checker,
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "should return 403 when the admin claim is not backed by the database",
			role:           "ADMIN",
			complex:        complex1,
			checker:        checker,
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "should return 403 when there is no role at all",
			role:           "",
			complex:        complex1,
			checker:        checker,
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "should fail closed with 500 when the staff lookup fails",
			role:           "GUARD",
			complex:        complex1,
			checker:        fakeStaff{err: errors.New("db down")},
			expectedStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := RequireStaffMiddleware(tc.checker, "GUARD", "ADMIN")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
			}))
			ctx := context.WithValue(context.Background(), UserIDKey, user.String())
			ctx = context.WithValue(ctx, ComplexIDKey, tc.complex.String())
			if tc.role != "" {
				ctx = context.WithValue(ctx, UserRoleKey, tc.role)
			}
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx))

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedStatus == http.StatusOK, called)
		})
	}
}

// Caso MW-E6 · RequireStaff sin complejo
// Técnica: Adivinación de errores.
// Entrada: —
// Debe hacer / esperado: 400
func TestRequireStaffMiddleware_MWE6(t *testing.T) {
	testCases := []struct {
		name           string
		expectedStatus int
	}{
		{
			name:           "should return 400 without running the handler when there is no resolved complex",
			expectedStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := RequireStaffMiddleware(fakeStaff{}, "GUARD")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))
			ctx := context.WithValue(context.Background(), UserIDKey, uuid.NewString())
			ctx = context.WithValue(ctx, UserRoleKey, "GUARD")
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx))

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.False(t, called, "handler must not run")
		})
	}
}

// Caso MW-E7 · Sobre de error
// Técnica: Partición en clases de equivalencia.
// Entrada: —
// Debe hacer / esperado: PERM_001 etc.
func TestRespondWithError_MWE7(t *testing.T) {
	testCases := []struct {
		name                string
		status              int
		message             string
		expectedContains    []string
		expectedContentType string
	}{
		{
			name:                "should write the same error envelope as the handlers when responding with an error",
			status:              http.StatusForbidden,
			message:             "nope",
			expectedContains:    []string{`"success":false`, `"code":"PERM_001"`, `"message":"nope"`},
			expectedContentType: "application/json",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			respondWithError(rec, tc.status, tc.message)

			assert.Equal(t, tc.status, rec.Code)
			assert.Equal(t, tc.expectedContentType, rec.Header().Get("Content-Type"))
			for _, want := range tc.expectedContains {
				assert.Contains(t, rec.Body.String(), want)
			}
		})
	}
}

type fakeStaff struct {
	// key: userID|complexID|role
	staff map[string]bool
	err   error
}

func (f fakeStaff) IsStaffOfComplex(_ context.Context, u, c uuid.UUID, role string) (bool, error) {
	return f.staff[u.String()+"|"+c.String()+"|"+role], f.err
}
