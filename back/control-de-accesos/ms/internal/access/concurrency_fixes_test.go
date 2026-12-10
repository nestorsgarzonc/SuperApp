package access

// Correcciones de los defectos que encontraron las pruebas de sistema de F5
// (entrega 3, front/system/tests/f5-concurrencia.spec.ts). Un caso por defecto.

import (
	"errors"
	"testing"

	"controldeaccesos/internal/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// H-F5-1: una preautorización ya usada no es "sin autorización": la segunda portería
// debe ver ALREADY_USED, igual que con un QR.
func TestFX01_PreAuthYaUsadaEsAlreadyUsed(t *testing.T) {
	testCases := []struct {
		name           string
		status         string
		expectedReason string
	}{
		{name: "should return ALREADY_USED when the only grant for that ID number was already used", status: StatusUsed, expectedReason: ReasonAlreadyUsed},
		{name: "should return CANCELLED when the only grant for that ID number was revoked", status: StatusCancelled, expectedReason: ReasonCancelled},
		{name: "should still return NO_AUTHORIZATION when the only grant for that ID number expired", status: StatusExpired, expectedReason: ReasonNoAuthorization},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.grant(func(g *AccessGrant) {
				g.Method = MethodPreAuth
				g.QRCodeHash = nil
				g.VisitorIDNumber = testutil.Ptr("1020345678")
				g.Status = tc.status
			})
			resp, err := w.svc.ValidateAccess(w.ctx(), ValidateAccessRequest{Method: MethodPreAuth, VisitorIDNumber: testutil.Ptr("1020345678")})
			require.NoError(t, err)
			assert.False(t, resp.Valid)
			assert.Equal(t, tc.expectedReason, resp.Reason)
		})
	}
}

// H-F5-3: si el residente revoca entre la lectura y el consumo, la portería debe ver
// CANCELLED, no "ya fue utilizado".
func TestFX02_RevocadoDuranteLaValidacionEsCancelled(t *testing.T) {
	w := newWorld()
	w.repo.revokeOnTryMark = true
	g := w.grant(nil)

	resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

	require.NoError(t, err)
	assert.False(t, resp.Valid)
	assert.Equal(t, ReasonCancelled, resp.Reason)
	assert.Equal(t, "status CANCELLED", w.aud.Only(t).Reason)
}

// H-F5-2: revocar un pase que ya no está activo dice por qué (409 en el handler),
// en vez de "no encontrado".
func TestFX03_RevocarPaseUsadoDiceQueYaSeUso(t *testing.T) {
	for _, status := range []string{StatusUsed, StatusCancelled, StatusExpired} {
		t.Run("should return ErrGrantNotCancellable for a "+status+" grant", func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.Status = status })

			err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

			var nc *ErrGrantNotCancellable
			require.True(t, errors.As(err, &nc), "got %v", err)
			assert.Equal(t, status, nc.Status)
		})
	}
}
