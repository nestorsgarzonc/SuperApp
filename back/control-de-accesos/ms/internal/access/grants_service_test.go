package access

// C2 — gestión de pases (service). Dobles: memRepo (fake), noCallsRepo (mock
// estricto), stub.Directory, stub.Membership (stub+logs), stub.QR, spy.Auditor y
// chanNotifier. Sin reloj ni aleatoriedad relevantes.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"controldeaccesos/internal/audit"
	"controldeaccesos/internal/notifier"
	"controldeaccesos/internal/qrsystem"
	"controldeaccesos/internal/testutil"
)

// Caso GS-01 · unidad inexistente
// Técnica: Tabla de decisión.
// Entrada: missing, en las 4 operaciones de creación
// Debe hacer / esperado: ErrUnitNotFound; repo sin llamadas; sin consulta de membresía; QR no
// emitido; auditoría DENIED (actor, complejo, unidad)
func TestCheckUnitOwnership_GS01(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "GS-01 should return ErrUnitNotFound when the unit does not exist in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "GS-01 should return ErrUnitNotFound when the unit does not exist in CreateQRBatch",
			operation: "CreateQRBatch",
		},
		{
			name:      "GS-01 should return ErrUnitNotFound when the unit does not exist in CreatePreAuth",
			operation: "CreatePreAuth",
		},
		{
			name:      "GS-01 should return ErrUnitNotFound when the unit does not exist in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.Missing = true
			w.build()
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitNotFound)
			assert.Zero(t, w.mem.CallCount(), "no debe consultarse la membresia de una unidad inexistente")
			assertDeniedGuard(t, w, err)
		})
	}
}

// Caso GS-02 · unidad de otro conjunto
// Técnica: Tabla de decisión.
// Entrada: complexID distinto
// Debe hacer / esperado: ErrUnitComplexMismatch, igual
func TestCheckUnitOwnership_GS02(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "GS-02 should return ErrUnitComplexMismatch when the unit belongs to another complex in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "GS-02 should return ErrUnitComplexMismatch when the unit belongs to another complex in CreateQRBatch",
			operation: "CreateQRBatch",
		},
		{
			name:      "GS-02 should return ErrUnitComplexMismatch when the unit belongs to another complex in CreatePreAuth",
			operation: "CreatePreAuth",
		},
		{
			name:      "GS-02 should return ErrUnitComplexMismatch when the unit belongs to another complex in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.ComplexID = uuid.New()
			w.build()
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitComplexMismatch)
			assert.Zero(t, w.mem.CallCount(), "no debe consultarse la membresia si la unidad es de otro conjunto")
			assertDeniedGuard(t, w, err)
		})
	}
}

// Caso GS-03 · no miembro
// Técnica: Tabla de decisión.
// Entrada: membership ok=false
// Debe hacer / esperado: ErrUnitAccessDenied; checker llamado 1 vez con (user, unit)
func TestCheckUnitOwnership_GS03(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "GS-03 should return ErrUnitAccessDenied when the user is not a member in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "GS-03 should return ErrUnitAccessDenied when the user is not a member in CreateQRBatch",
			operation: "CreateQRBatch",
		},
		{
			name:      "GS-03 should return ErrUnitAccessDenied when the user is not a member in CreatePreAuth",
			operation: "CreatePreAuth",
		},
		{
			name:      "GS-03 should return ErrUnitAccessDenied when the user is not a member in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.mem.OK = false
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			require.Len(t, w.mem.Calls, 1, "la membresia debe consultarse una vez")
			assert.Equal(t, w.userID, w.mem.Calls[0].User)
			assert.Equal(t, w.unitID, w.mem.Calls[0].Unit)
			assertDeniedGuard(t, w, err)
		})
	}
}

// Caso GS-04 · falla el checker
// Técnica: Adivinación de errores.
// Entrada: err
// Debe hacer / esperado: se propaga el error original (no ErrUnitAccessDenied)
func TestCheckUnitOwnership_GS04(t *testing.T) {
	boom := errors.New("membership db down")
	testCases := []struct {
		name      string
		checkErr  error
		operation string
	}{
		{
			name:      "should propagate the original error and not turn it into a denial when the membership checker fails",
			checkErr:  boom,
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.mem.Err = tc.checkErr
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, tc.checkErr)
			assert.NotErrorIs(t, err, ErrUnitAccessDenied)
			assertDeniedGuard(t, w, err)
		})
	}
}

// Caso GS-05 · checker nil
// Técnica: Adivinación de errores.
// Entrada: unitChecker=nil
// Debe hacer / esperado: ErrUnitAccessDenied
func TestCheckUnitOwnership_GS05(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "should return ErrUnitAccessDenied when there is no unit checker",
			operation: "CreatePreAuth",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.unitChecker = nil
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			assertDeniedGuard(t, w, err)
		})
	}
}

// Caso GS-06 · falla el directorio
// Técnica: Adivinación de errores.
// Entrada: lookupErr
// Debe hacer / esperado: error envuelto "failed to load unit"; no es ErrUnitNotFound
func TestCheckUnitOwnership_GS06(t *testing.T) {
	boom := errors.New("directory down")
	testCases := []struct {
		name        string
		lookupErr   error
		operation   string
		expectedMsg string
	}{
		{
			name:        "should wrap the error as 'failed to load unit' and not as ErrUnitNotFound when the directory fails",
			lookupErr:   boom,
			operation:   "CreateQRCode",
			expectedMsg: "failed to load unit",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.LookupErr = tc.lookupErr
			w.build()
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, tc.lookupErr)
			assert.ErrorContains(t, err, tc.expectedMsg)
			assert.NotErrorIs(t, err, ErrUnitNotFound, "un fallo del directorio no es 'unidad inexistente'")
			assertDeniedGuard(t, w, err)
		})
	}
}

// Caso GS-07 · QR vs PRE_AUTH en CreateAccessGrant (a,b) + error de repo (c)
// Técnica: Partición en clases de equivalencia.
// Entrada: método QR/PRE_AUTH
// Debe hacer / esperado: QR: qrCode del stub llega al repo; PRE_AUTH: Issue 0 y qrCode ""; c:
// error propagado sin auditoría
func TestCreateAccessGrant_GS07(t *testing.T) {
	until := time.Now().Add(time.Hour)
	boom := errors.New("insert failed")
	testCases := []struct {
		name           string
		method         string
		qrCodes        []string
		repoErr        error
		expectedQRCode string
		expectedIssued int
		expectedErr    error
		expectedAudits int
	}{
		{
			name:           "GS-07a should use the code of the QR system when the method is QR",
			method:         MethodQR,
			qrCodes:        []string{"CODE-1"},
			expectedQRCode: "CODE-1",
			expectedIssued: 1,
			expectedAudits: 1,
		},
		{
			name:           "GS-07b should not issue a QR when the method is PRE_AUTH",
			method:         MethodPreAuth,
			expectedAudits: 1,
		},
		{
			name:        "GS-07c should propagate the repository error without auditing ALLOWED when the insert fails",
			method:      MethodPreAuth,
			repoErr:     boom,
			expectedErr: boom,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.Codes = tc.qrCodes
			if tc.repoErr != nil {
				w.repo.errOn["CreateAccessGrant"] = tc.repoErr
			}
			req := CreateAccessGrantRequest{UnitID: w.unitID, Method: tc.method, VisitorType: VisitorTypeGuest, VisitorName: "Luis", ValidUntil: until}
			if tc.method == MethodPreAuth {
				req.VisitorIDNumber = testutil.Ptr("77")
			}

			g, err := w.svc.CreateAccessGrant(w.ctx(), w.complexID, w.userID, req)

			if tc.expectedErr != nil {
				assert.ErrorIs(t, err, tc.expectedErr)
				assert.Empty(t, w.aud.All())
				return
			}
			require.NoError(t, err)
			require.Len(t, w.repo.createReqs, 1)
			assert.Equal(t, tc.expectedQRCode, w.repo.createReqs[0].qrCode)
			issued, _ := w.qr.Counts()
			assert.Equal(t, tc.expectedIssued, issued)
			assert.Len(t, w.aud.All(), tc.expectedAudits)
			if tc.method == MethodQR {
				require.NotNil(t, g.QRCodeHash)
				assert.Equal(t, tc.expectedQRCode, *g.QRCodeHash)
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultAllowed, e.Result)
				require.NotNil(t, e.ResourceID)
				assert.Equal(t, g.ID, *e.ResourceID)
			}
		})
	}
}

// Caso GS-08 · QR caído en CreateQRCode / CreateAccessGrant
// Técnica: Adivinación de errores.
// Entrada: issueErr
// Debe hacer / esperado: ErrUnavailable; repo sin llamadas; DENIED "qr system unavailable"
func TestCreateQRCode_GS08(t *testing.T) {
	down := &qrsystem.UnavailableError{Cause: qrsystem.CauseCircuitOpen, RetryAfter: 5 * time.Second}
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "GS-08 should return ErrUnavailable and write nothing when the QR system is down in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "GS-08 should return ErrUnavailable and write nothing when the QR system is down in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.IssueErr = down
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, qrsystem.ErrUnavailable)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, "qr system unavailable", e.Reason)
			assert.Equal(t, ActionCreateGrant, e.Action)
		})
	}
}

// Caso GS-09 · valores por defecto de CreateQRCode (a–f)
// Técnica: Partición en clases de equivalencia.
// Entrada: sin nombre, GetUnitName con error, nombre vacío/blanco/error, código de 4000 chars,
// error de repo
// Debe hacer / esperado: "Guest"; data URL PNG válido; "Unknown Unit"; "Self"; sin imagen pero
// creado; error propagado
func TestCreateQRCode_GS09(t *testing.T) {
	until := time.Now().Add(time.Hour)
	boom := errors.New("insert failed")
	testCases := []struct {
		name  string
		setup func(w *world)
		visit *string
		check func(t *testing.T, w *world, resp *AccessGrantResponse, err error)
	}{
		{
			name:  "GS-09a should default to Guest and return a valid PNG data URL when no visitor name is given",
			setup: func(w *world) { w.qr.Codes = []string{"ABC123"} },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Guest", w.repo.createReqs[0].VisitorName)
				assert.Equal(t, "Guest", resp.VisitorName)
				assert.Equal(t, MethodQR, w.repo.createReqs[0].Method)
				assert.Equal(t, VisitorTypeVisitor, w.repo.createReqs[0].VisitorType)
				const prefix = "data:image/png;base64,"
				require.True(t, strings.HasPrefix(resp.QRCodeURL, prefix), "QRCodeURL sin prefijo")
				png, decodeErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(resp.QRCodeURL, prefix))
				require.NoError(t, decodeErr)
				assert.True(t, bytes.HasPrefix(png, []byte("\x89PNG")), "la imagen debe ser un PNG valido")
				assert.Equal(t, "A-101", resp.UnitName)
				assert.Equal(t, "Ana", resp.CreatorName)
				assert.Equal(t, audit.ResultAllowed, w.aud.Only(t).Result)
			},
		},
		{
			name:  "GS-09b should keep the visitor name when it is provided",
			visit: testutil.Ptr("Marta"),
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Marta", resp.VisitorName)
			},
		},
		{
			name:  "GS-09c should use Unknown Unit when the unit name lookup fails",
			setup: func(w *world) { w.dir.UnitErr = errors.New("x"); w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Unknown Unit", resp.UnitName)
			},
		},
		{
			name:  "GS-09d should use Self when the creator display name is empty",
			setup: func(w *world) { w.dir.DisplayName = ""; w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Self", resp.CreatorName)
			},
		},
		{
			name:  "GS-09d should use Self when the creator display name is blank",
			setup: func(w *world) { w.dir.DisplayName = "   "; w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Self", resp.CreatorName)
			},
		},
		{
			name:  "GS-09d should use Self when the creator display name lookup fails",
			setup: func(w *world) { w.dir.DisplayName, w.dir.DisplayErr = "Ana", errors.New("x"); w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Self", resp.CreatorName)
			},
		},
		{
			name:  "GS-09e should create the grant without an image when the code is too long",
			setup: func(w *world) { w.qr.Codes = []string{strings.Repeat("A", 4000)} },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Empty(t, resp.QRCodeURL)
				assert.NotEqual(t, uuid.Nil, resp.ID)
			},
		},
		{
			name:  "GS-09f should propagate the error when the repository fails",
			setup: func(w *world) { w.repo.errOn["CreateAccessGrant"] = boom },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				assert.ErrorIs(t, err, boom)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			if tc.setup != nil {
				tc.setup(w)
			}

			resp, err := w.svc.CreateQRCode(w.ctx(), w.complexID, w.userID, CreateQRCodeRequest{UnitID: w.unitID, VisitorName: tc.visit, ValidUntil: until})

			tc.check(t, w, resp, err)
		})
	}
}

// Caso GS-10 · CreatePreAuth feliz (+error de repo)
// Técnica: Partición en clases de equivalencia.
// Entrada: miembros [actor, vecino]
// Debe hacer / esperado: Method PRE_AUTH, cédula/tipo/detalles al repo; ALLOWED; notify
// grant_created solo al vecino
func TestCreatePreAuth_GS10(t *testing.T) {
	boom := errors.New("x")
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "GS-10a should persist a PRE_AUTH grant, audit ALLOWED and notify only the neighbour when it is created",
			run: func(t *testing.T) {
				w := newWorld()
				neighbour := uuid.New()
				w.dir.Members = []uuid.UUID{w.userID, neighbour}
				n := w.withNotifier()
				from, until := time.Now(), time.Now().Add(3*time.Hour)
				detail := "entrega"

				g, err := w.svc.CreatePreAuth(w.ctx(), w.complexID, w.userID, CreatePreAuthRequest{UnitID: w.unitID, VisitorName: "Luis", VisitorIDNumber: "C-123", VisitorType: VisitorTypeDelivery, ValidFrom: from, ValidUntil: until, Details: &detail})

				require.NoError(t, err)
				r := w.repo.createReqs[0]
				assert.Equal(t, MethodPreAuth, r.Method)
				require.NotNil(t, r.VisitorIDNumber)
				assert.Equal(t, "C-123", *r.VisitorIDNumber)
				assert.Equal(t, VisitorTypeDelivery, r.VisitorType)
				require.NotNil(t, r.Details)
				assert.Equal(t, detail, *r.Details)
				issued, _ := w.qr.Counts()
				assert.Zero(t, issued, "PRE_AUTH no usa el sistema QR")
				assert.Nil(t, g.QRCodeHash)
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultAllowed, e.Result)
				assert.Equal(t, ActionCreateGrant, e.Action)
				ev := waitEvent(t, *n)
				assert.Equal(t, eventGrantCreated, ev.Data["event"])
				assert.Equal(t, []uuid.UUID{neighbour}, ev.UserIDs, "la notificacion debe ir al vecino y no al actor")
				assert.Equal(t, notifier.CategoryAccess, ev.Category)
			},
		},
		{
			name: "GS-10b should propagate the error when the repository fails",
			run: func(t *testing.T) {
				w := newWorld()
				w.repo.errOn["CreateAccessGrant"] = boom

				_, err := w.svc.CreatePreAuth(w.ctx(), w.complexID, w.userID, CreatePreAuthRequest{UnitID: w.unitID})

				assert.ErrorIs(t, err, boom)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// Caso GS-11 · Get de otro conjunto
// Técnica: Tabla de decisión.
// Entrada: pase de otro complejo
// Debe hacer / esperado: ErrUnitAccessDenied; membresía no consultada; razón "cross-tenant access
// attempt"
func TestGetAccessGrant_GS11(t *testing.T) {
	testCases := []struct {
		name           string
		expectedReason string
	}{
		{
			name:           "should return ErrUnitAccessDenied without checking membership when the grant belongs to another complex",
			expectedReason: "cross-tenant access attempt",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.ComplexID = uuid.New() })

			got, err := w.svc.GetAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			assert.Nil(t, got)
			assert.Zero(t, w.mem.CallCount(), "no debe consultarse la membresia de un pase de otro conjunto")
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, ActionGetGrant, e.Action)
			assert.Equal(t, tc.expectedReason, e.Reason)
		})
	}
}

// Caso GS-12 · Get no miembro / inexistente / feliz
// Técnica: Tabla de decisión.
// Entrada: —
// Debe hacer / esperado: denegado + auditoría; ErrAccessGrantNotFound; devuelve el pase
func TestGetAccessGrant_GS12(t *testing.T) {
	testCases := []struct {
		name           string
		isMember       bool
		existing       bool
		expectedErr    error
		expectedAudits int
	}{
		{
			name:           "GS-12a should return ErrUnitAccessDenied and audit DENIED when the user is not a member",
			existing:       true,
			expectedErr:    ErrUnitAccessDenied,
			expectedAudits: 1,
		},
		{
			name:        "GS-12b should return ErrAccessGrantNotFound when the grant does not exist",
			isMember:    true,
			expectedErr: ErrAccessGrantNotFound,
		},
		{
			name:     "GS-12c should return the grant when the user is a member",
			isMember: true,
			existing: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.mem.OK = tc.isMember
			id := uuid.New()
			if tc.existing {
				id = w.grant(nil).ID
			}

			got, err := w.svc.GetAccessGrant(w.ctx(), w.complexID, w.userID, id)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Len(t, w.aud.All(), tc.expectedAudits)
			if tc.expectedErr != nil {
				assert.Nil(t, got)
			} else {
				require.NotNil(t, got)
				assert.Equal(t, id, got.ID)
			}
			if tc.expectedAudits == 1 {
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultDenied, e.Result)
				assert.Equal(t, ErrUnitAccessDenied.Error(), e.Reason)
			}
		})
	}
}

// Caso GS-13 · Cancel otro conjunto / no miembro
// Técnica: Tabla de decisión.
// Entrada: —
// Debe hacer / esperado: denegado; CancelAccessGrant del repo 0 llamadas; pase sigue ACTIVE
func TestCancelAccessGrant_GS13(t *testing.T) {
	testCases := []struct {
		name  string
		setup func(w *world) AccessGrant
	}{
		{
			name:  "GS-13a should deny and keep the grant ACTIVE when it belongs to another complex",
			setup: func(w *world) AccessGrant { return w.grant(func(g *AccessGrant) { g.ComplexID = uuid.New() }) },
		},
		{
			name: "GS-13b should deny and keep the grant ACTIVE when the user is not a member",
			setup: func(w *world) AccessGrant {
				w.mem.OK = false
				return w.grant(nil)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := tc.setup(w)

			err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			assert.Zero(t, w.repo.count("CancelAccessGrant"))
			assert.Equal(t, StatusActive, w.repo.snapshot(g.ID).Status, "el pase no debe cancelarse")
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, ActionCancelGrant, e.Action)
		})
	}
}

// Caso GS-14 · Cancel feliz (+inexistente, +fallo de escritura)
// Técnica: Transición de estados.
// Entrada: pase ACTIVE
// Debe hacer / esperado: ACTIVE→CANCELLED; ALLOWED; notify grant_cancelled al vecino; fallo ⇒ sin
// ALLOWED
func TestCancelAccessGrant_GS14(t *testing.T) {
	boom := errors.New("update failed")
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "GS-14a should cancel the grant, audit ALLOWED and notify the neighbour when the user is a member",
			run: func(t *testing.T) {
				w := newWorld()
				neighbour := uuid.New()
				w.dir.Members = []uuid.UUID{w.userID, neighbour}
				n := w.withNotifier()
				g := w.grant(nil)

				err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

				require.NoError(t, err)
				assert.Equal(t, StatusCancelled, w.repo.snapshot(g.ID).Status)
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultAllowed, e.Result)
				assert.Equal(t, ActionCancelGrant, e.Action)
				require.NotNil(t, e.ResourceID)
				assert.Equal(t, g.ID, *e.ResourceID)
				ev := waitEvent(t, *n)
				assert.Equal(t, eventGrantCancelled, ev.Data["event"])
				assert.Equal(t, []uuid.UUID{neighbour}, ev.UserIDs)
			},
		},
		{
			name: "GS-14b should return ErrAccessGrantNotFound when the grant does not exist",
			run: func(t *testing.T) {
				w := newWorld()

				err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, uuid.New())

				assert.ErrorIs(t, err, ErrAccessGrantNotFound)
			},
		},
		{
			name: "GS-14c should not audit ALLOWED when the write fails",
			run: func(t *testing.T) {
				w := newWorld()
				w.repo.errOn["CancelAccessGrant"] = boom
				g := w.grant(nil)

				err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

				assert.ErrorIs(t, err, boom)
				assert.Empty(t, w.aud.All())
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// Caso GS-16 · lote
// Técnica: Valores límite.
// Entrada: falla 1.er código; n=1; n=100; falla de tx
// Debe hacer / esperado: 0 escrituras (mock estricto); 1 y 100 pases en 1 transacción con 1/100
// códigos emitidos; error "failed to create QR batch"
func TestCreateQRBatch_GS16(t *testing.T) {
	boom := errors.New("tx failed")
	testCases := []struct {
		name           string
		quantity       int
		issueErr       error
		txErr          error
		expectedErr    error
		expectedMsg    string
		expectedReason string
	}{
		{
			name:           "GS-16a should write nothing and audit DENIED when the first code fails",
			quantity:       5,
			issueErr:       &qrsystem.UnavailableError{Cause: qrsystem.CauseError},
			expectedErr:    qrsystem.ErrUnavailable,
			expectedReason: "qr system unavailable",
		},
		{
			name:           "GS-16b should create 1 grant in one transaction when the quantity is 1",
			quantity:       1,
			expectedReason: "batch of 1",
		},
		{
			name:           "GS-16b should create 100 grants in one transaction when the quantity is 100",
			quantity:       100,
			expectedReason: "batch of 100",
		},
		{
			name:        "GS-16c should wrap the error and not audit ALLOWED when the transaction fails",
			quantity:    3,
			txErr:       boom,
			expectedErr: boom,
			expectedMsg: "failed to create QR batch",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.IssueErr = tc.issueErr
			if tc.issueErr != nil {
				w.svc.repo = noCallsRepo{t}
			}
			if tc.txErr != nil {
				w.repo.errOn["CreateAccessGrantsTx"] = tc.txErr
			}

			grants, err := w.svc.CreateQRBatch(w.ctx(), w.complexID, w.userID, CreateQRBatchRequest{UnitID: w.unitID, Quantity: tc.quantity, ValidFrom: time.Now(), ValidUntil: time.Now().Add(2 * time.Hour)})

			if tc.expectedErr != nil {
				assert.ErrorIs(t, err, tc.expectedErr)
				if tc.expectedMsg != "" {
					assert.ErrorContains(t, err, tc.expectedMsg)
					assert.Empty(t, w.aud.All())
					return
				}
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultDenied, e.Result)
				assert.Equal(t, tc.expectedReason, e.Reason)
				return
			}
			require.NoError(t, err)
			assert.Len(t, grants, tc.quantity)
			assert.Equal(t, 1, w.repo.count("CreateAccessGrantsTx"), "todo debe ir en UNA transaccion")
			assert.Zero(t, w.repo.count("CreateAccessGrant"))
			assert.Len(t, w.repo.txReqs[0], tc.quantity)
			issued, _ := w.qr.Counts()
			assert.Equal(t, tc.quantity, issued)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultAllowed, e.Result)
			assert.Equal(t, tc.expectedReason, e.Reason)
		})
	}
}

// Caso GS-17 · QRSystemStatus
// Técnica: Partición en clases de equivalencia.
// Entrada: qr nil / stub
// Debe hacer / esperado: {true,"CLOSED"} / lo del stub
func TestQRSystemStatus_GS17(t *testing.T) {
	down := qrsystem.Public{Available: false, State: "OPEN", RetryAfterSeconds: 7}
	testCases := []struct {
		name     string
		wired    bool
		avail    qrsystem.Public
		expected qrsystem.Public
	}{
		{
			name:     "should report available and CLOSED when there is no QR system",
			expected: qrsystem.Public{Available: true, State: "CLOSED"},
		},
		{
			name:     "should report what the QR system says when it is wired",
			wired:    true,
			avail:    down,
			expected: down,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.Avail = tc.avail
			if !tc.wired {
				w.svc.qr = nil
			}

			got := w.svc.QRSystemStatus()

			assert.Equal(t, tc.expected, got)
		})
	}
}

// Caso GS-18 · ramas auxiliares de notify (extra)
// Técnica: Partición en clases de equivalencia, Adivinación de errores.
// Entrada: nombres vacíos; error de miembros; evento desconocido; sin notifier / sin pase
// Debe hacer / esperado: textos por defecto; no se notifica
func TestNotify_GS18(t *testing.T) {
	grant := func(w *world, name string) *AccessGrant {
		return &AccessGrant{ID: uuid.New(), ComplexID: w.complexID, UnitID: w.unitID, VisitorName: name, Method: MethodQR}
	}
	expectNothing := func(t *testing.T, n *chanNotifier, wait time.Duration) {
		t.Helper()
		select {
		case ev := <-n.Events:
			assert.Fail(t, "no se esperaba notificacion", "%+v", ev)
		case <-time.After(wait):
		}
	}
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "GS-18a should use the default texts when the visitor and unit names are blank",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.Members, w.dir.UnitName = []uuid.UUID{uuid.New()}, "  "
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCreated, grant(w, "  "), nil)

				ev := waitEvent(t, *n)
				assert.Contains(t, ev.Body, "Un visitante")
				assert.Contains(t, ev.Body, "tu unidad")
			},
		},
		{
			name: "GS-18b should include the visitor and unit names in the body when the grant is cancelled",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.Members = []uuid.UUID{uuid.New()}
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCancelled, grant(w, "Juan"), nil)

				ev := waitEvent(t, *n)
				assert.Equal(t, "Acceso cancelado", ev.Title)
				assert.Contains(t, ev.Body, "Juan")
				assert.Contains(t, ev.Body, "A-101")
			},
		},
		{
			name: "GS-18c should not notify when resolving the members fails",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.MembersErr = errors.New("directory down")
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCreated, grant(w, "Juan"), nil)

				expectNothing(t, n, 200*time.Millisecond)
			},
		},
		{
			name: "GS-18d should not notify when the event is unknown",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.Members = []uuid.UUID{uuid.New()}
				n := w.withNotifier()

				w.svc.notify(w.ctx(), "otro_evento", grant(w, "Juan"), nil)

				expectNothing(t, n, 200*time.Millisecond)
			},
		},
		{
			name: "GS-18e should do nothing when there is no notifier or no grant",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.notify(w.ctx(), eventGrantCreated, grant(w, "Juan"), nil) // notifier nil
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCreated, nil, nil)

				expectNothing(t, n, 100*time.Millisecond)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// Caso GS-19 · delegaciones y QR no cableado (extra)
// Técnica: Partición en clases de equivalencia.
// Entrada: GetUnitAccessGrants, GrantSummary, qr=nil
// Debe hacer / esperado: argumentos reenviados; qrCode vacío
func TestService_GS19(t *testing.T) {
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "GS-19a should filter by unit and status when GetUnitAccessGrants is called",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.repo = unitGrantsRepo{Repository: w.repo, want: w.unitID, t: t}
				status := StatusActive

				_, err := w.svc.GetUnitAccessGrants(w.ctx(), w.unitID, &status)

				assert.NoError(t, err)
			},
		},
		{
			name: "GS-19b should return what the repository reports when GrantSummary is called",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.repo = summaryRepo{Repository: w.repo, sum: &GrantSummary{Total: 9, Active: 4}}

				got, err := w.svc.GrantSummary(w.ctx(), w.complexID)

				require.NoError(t, err)
				assert.Equal(t, 9, got.Total)
				assert.Equal(t, 4, got.Active)
			},
		},
		{
			name: "GS-19c should send an empty qrCode to the repository when there is no QR system",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.qr = nil

				_, err := w.svc.CreateAccessGrant(w.ctx(), w.complexID, w.userID, CreateAccessGrantRequest{UnitID: w.unitID, Method: MethodQR, VisitorType: VisitorTypeGuest, VisitorName: "Luis", ValidUntil: w.validUntil()})

				require.NoError(t, err)
				assert.Empty(t, w.repo.createReqs[0].qrCode, "el repo deriva el codigo")
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// ── dobles y utilidades ─────────────────────────────────────────────────────

func (w *world) validUntil() time.Time { return time.Now().Add(2 * time.Hour) }

// createOps son las 4 operaciones de escritura protegidas por checkUnitOwnership.
func (w *world) createOps() map[string]func() error {
	until := w.validUntil()
	return map[string]func() error{
		"CreateQRCode": func() error {
			_, err := w.svc.CreateQRCode(w.ctx(), w.complexID, w.userID, CreateQRCodeRequest{UnitID: w.unitID, ValidUntil: until})
			return err
		},
		"CreateQRBatch": func() error {
			_, err := w.svc.CreateQRBatch(w.ctx(), w.complexID, w.userID, CreateQRBatchRequest{UnitID: w.unitID, Quantity: 2, ValidFrom: time.Now(), ValidUntil: until})
			return err
		},
		"CreatePreAuth": func() error {
			_, err := w.svc.CreatePreAuth(w.ctx(), w.complexID, w.userID, CreatePreAuthRequest{UnitID: w.unitID, VisitorName: "Luis", VisitorIDNumber: "123", VisitorType: VisitorTypeGuest, ValidFrom: time.Now(), ValidUntil: until})
			return err
		},
		"CreateAccessGrant": func() error {
			_, err := w.svc.CreateAccessGrant(w.ctx(), w.complexID, w.userID, CreateAccessGrantRequest{UnitID: w.unitID, Method: MethodQR, VisitorType: VisitorTypeGuest, VisitorName: "Luis", ValidUntil: until})
			return err
		},
	}
}

// assertDeniedGuard verifica la salida de una guarda IDOR: error, repo intacto
// (el mock estricto ya falla si se toca), QR no emitido y auditoría DENIED.
func assertDeniedGuard(t *testing.T, w *world, err error) {
	t.Helper()
	issued, _ := w.qr.Counts()
	assert.Zero(t, issued, "no debe emitirse ningun QR antes de pasar las guardas")
	e := w.aud.Only(t)
	assert.Equal(t, audit.ResultDenied, e.Result)
	assert.Equal(t, ActionCreateGrant, e.Action)
	assert.Equal(t, err.Error(), e.Reason)
	require.NotNil(t, e.ActorID, "la auditoria debe identificar al actor")
	assert.Equal(t, w.userID, *e.ActorID)
	require.NotNil(t, e.ComplexID, "la auditoria debe identificar el complejo")
	assert.Equal(t, w.complexID, *e.ComplexID)
	require.NotNil(t, e.ResourceID, "la auditoria debe identificar la unidad")
	assert.Equal(t, w.unitID, *e.ResourceID)
}

// unitGrantsRepo / summaryRepo: STUBs de una sola respuesta sobre memRepo (el resto delega).
type unitGrantsRepo struct {
	Repository
	want uuid.UUID
	t    *testing.T
}

func (r unitGrantsRepo) GetUnitAccessGrants(_ context.Context, unit uuid.UUID, status *string) ([]*AccessGrant, error) {
	assert.Equal(r.t, r.want, unit)
	if assert.NotNil(r.t, status) {
		assert.Equal(r.t, StatusActive, *status)
	}
	return nil, nil
}

type summaryRepo struct {
	Repository
	sum *GrantSummary
}

func (r summaryRepo) GrantSummary(context.Context, uuid.UUID) (*GrantSummary, error) {
	return r.sum, nil
}
