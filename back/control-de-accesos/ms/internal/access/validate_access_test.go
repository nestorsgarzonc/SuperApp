package access

// C1 — service.ValidateAccess. Dobles: memRepo (fake), noCallsRepo (mock
// estricto), stub.QR, stub.Directory, spy.Auditor, chanNotifier. El reloj es el
// real: las ventanas usan fechas relativas (margen de +-1 h respecto de now),
// por lo que los limites exactos (VA-13 b/c, VA-14) quedan sin probar (sin R1).

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"controldeaccesos/internal/audit"
	"controldeaccesos/internal/notifier"
	"controldeaccesos/internal/qrsystem"
	"controldeaccesos/internal/testdoubles/spy"
	"controldeaccesos/internal/testutil"
)

// Caso VA-01 · ctx sin complejo
// Técnica: Tabla de decisión.
// Entrada: ctx solo usuario
// Debe hacer / esperado: ErrComplexIDRequired; auditoría DENIED con ComplexID nil; repo sin
// llamadas (mock estricto)
func TestVA01_ContextoSinComplejoEsComplexIDRequired(t *testing.T) {
	testCases := []struct {
		name        string
		expectedErr error
	}{
		{
			name:        "should return ErrComplexIDRequired and audit DENIED with the actor when the context has no complex",
			expectedErr: ErrComplexIDRequired,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.repo = noCallsRepo{t}

			resp, err := w.svc.ValidateAccess(ctxWith(w.userID, uuid.Nil), qrReq("x"))

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Nil(t, resp)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Nil(t, e.ComplexID)
			assert.Equal(t, ActionValidateGrant, e.Action)
			require.NotNil(t, e.ActorID, "el actor debe quedar auditado")
			assert.Equal(t, w.userID, *e.ActorID)
		})
	}
}

// Caso VA-02 · método no soportado
// Técnica: Tabla de decisión, Partición en clases de equivalencia.
// Entrada: "", "qr", "FACE"
// Debe hacer / esperado: ErrUnsupportedMethod; DENIED; repo sin llamadas
func TestVA02_MetodoNoSoportado(t *testing.T) {
	testCases := []struct {
		name   string
		method string
	}{
		{
			name:   "should return ErrUnsupportedMethod when the method is empty",
			method: "",
		},
		{
			name:   "should return ErrUnsupportedMethod when the method is lowercase",
			method: "qr",
		},
		{
			name:   "should return ErrUnsupportedMethod when the method is FACE",
			method: "FACE",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.repo = noCallsRepo{t}

			resp, err := w.svc.ValidateAccess(w.ctx(), ValidateAccessRequest{Method: tc.method})

			assert.ErrorIs(t, err, ErrUnsupportedMethod)
			assert.Nil(t, resp)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			require.NotNil(t, e.ComplexID)
			assert.Equal(t, w.complexID, *e.ComplexID)
		})
	}
}

// Caso VA-03 · QR sin código
// Técnica: Tabla de decisión, Valores límite.
// Entrada: nil, ""
// Debe hacer / esperado: ErrQRCodeRequired; lector y repo sin llamadas
func TestVA03_QRSinCodigo(t *testing.T) {
	empty := ""
	testCases := []struct {
		name    string
		request ValidateAccessRequest
	}{
		{
			name:    "VA-03a should return ErrQRCodeRequired when the QR code is nil",
			request: ValidateAccessRequest{Method: MethodQR},
		},
		{
			name:    "VA-03b should return ErrQRCodeRequired when the QR code is empty",
			request: ValidateAccessRequest{Method: MethodQR, QRCode: &empty},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.repo = noCallsRepo{t}

			resp, err := w.svc.ValidateAccess(w.ctx(), tc.request)

			assert.ErrorIs(t, err, ErrQRCodeRequired)
			assert.Nil(t, resp)
			_, scanned := w.qr.Counts()
			assert.Zero(t, scanned, "el lector QR no debe consultarse sin codigo")
			assert.Equal(t, audit.ResultDenied, w.aud.Only(t).Result)
		})
	}
}

// Caso VA-04 · lector QR caído
// Técnica: Tabla de decisión.
// Entrada: scanErr UnavailableError
// Debe hacer / esperado: ErrUnavailable; repo sin llamadas; razón "qr system unavailable"
func TestVA04_LectorQRCaido(t *testing.T) {
	testCases := []struct {
		name           string
		scanErr        error
		expectedReason string
	}{
		{
			name:           "should return ErrUnavailable and audit the reason when the QR reader is down",
			scanErr:        &qrsystem.UnavailableError{Cause: qrsystem.CauseTimeout, RetryAfter: time.Second},
			expectedReason: "qr system unavailable",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.repo = noCallsRepo{t}
			w.qr.ScanErr = tc.scanErr

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq("x"))

			assert.ErrorIs(t, err, qrsystem.ErrUnavailable)
			assert.Nil(t, resp)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, tc.expectedReason, e.Reason)
		})
	}
}

// Caso VA-05 · QR inexistente
// Técnica: Tabla de decisión.
// Entrada: repo vacío
// Debe hacer / esperado: Valid=false, NOT_FOUND, sin pase
func TestVA05_QRInexistenteEsNotFound(t *testing.T) {
	testCases := []struct {
		name           string
		code           string
		expectedReason string
	}{
		{
			name:           "should return NOT_FOUND without a grant when the QR does not exist",
			code:           "no-existe",
			expectedReason: ReasonNotFound,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(tc.code))

			assertDenied(t, resp, err, tc.expectedReason)
			assert.Nil(t, resp.AccessGrant, "no debe devolver ningun pase")
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, ErrAccessGrantNotFound.Error(), e.Reason)
		})
	}
}

// Caso VA-06 · QR de otro conjunto
// Técnica: Tabla de decisión, Adivinación de errores.
// Entrada: pase de complejo B, ctx A
// Debe hacer / esperado: respuesta DeepEqual a la de código inexistente; no se consume; auditoría
// con razón real
func TestVA06_QRDeOtroConjuntoEsNotFound(t *testing.T) {
	testCases := []struct {
		name           string
		expectedReason string
		expectedAudits int
	}{
		{
			name:           "should answer exactly like an unknown code and not consume the grant when the QR belongs to another complex",
			expectedReason: "QR belongs to a different complex",
			expectedAudits: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.ComplexID = uuid.New() })

			other, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))
			assertDenied(t, other, err, ReasonNotFound)
			unknown, err := w.svc.ValidateAccess(w.ctx(), qrReq("no-existe"))
			assertDenied(t, unknown, err, ReasonNotFound)

			assert.Equal(t, unknown, other, "la respuesta debe ser indistinguible")
			assert.Zero(t, w.repo.count("TryMarkGrantUsed"))
			assert.Equal(t, StatusActive, w.repo.snapshot(g.ID).Status, "un pase ajeno no debe consumirse")
			es := w.aud.All()
			require.Len(t, es, tc.expectedAudits)
			assert.Equal(t, tc.expectedReason, es[0].Reason, "la auditoria debe guardar la razon real")
			assert.Equal(t, audit.ResultDenied, es[0].Result)
		})
	}
}

// Caso VA-07 · fallo de BD (a: QR, b: PRE_AUTH)
// Técnica: Tabla de decisión, Adivinación de errores.
// Entrada: errOn
// Debe hacer / esperado: error propagado, sin resp
func TestVA07_FalloDeBDSePropaga(t *testing.T) {
	boom := errors.New("db down")
	testCases := []struct {
		name    string
		failing string
		request ValidateAccessRequest
	}{
		{
			name:    "VA-07a should propagate the error without a response when the QR lookup fails",
			failing: "GetAccessGrantByQRHash",
			request: qrReq("x"),
		},
		{
			name:    "VA-07b should propagate the error without a response when the PRE_AUTH lookup fails",
			failing: "GetActiveAccessGrantsByVisitorID",
			request: preReq("123"),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.repo.errOn[tc.failing] = boom

			resp, err := w.svc.ValidateAccess(w.ctx(), tc.request)

			assert.ErrorIs(t, err, boom, "el error de BD debe propagarse (no Valid=false)")
			assert.Nil(t, resp)
		})
	}
}

// Caso VA-08 · camino feliz (a QR, b PRE_AUTH, c sin lector cableado)
// Técnica: Tabla de decisión, Transición de estados.
// Entrada: pase ACTIVE vigente
// Debe hacer / esperado: Valid=true + unidad; TryMark 1 vez con usedBy=actor; estado USED;
// auditoría ALLOWED; evento grant_validated categoría VISITOR
func TestVA08_CaminoFelizConsumeElPase(t *testing.T) {
	member := uuid.New()
	testCases := []struct {
		name   string
		withQR bool
	}{
		{
			name:   "VA-08a should consume the grant, audit ALLOWED and notify the unit when a QR is valid",
			withQR: true,
		},
		{
			name:   "VA-08c should consume the grant, audit ALLOWED and notify the unit when no QR reader is wired",
			withQR: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.Members = []uuid.UUID{member}
			n := w.withNotifier()
			if !tc.withQR {
				w.svc.qr = nil
			}
			g := w.grant(nil)

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			require.NoError(t, err)
			require.NotNil(t, resp)
			assert.True(t, resp.Valid)
			require.NotNil(t, resp.UnitName)
			assert.Equal(t, "A-101", *resp.UnitName)
			require.NotNil(t, resp.UnitID)
			assert.Equal(t, w.unitID, *resp.UnitID)
			require.NotNil(t, resp.AccessGrant)
			assert.Equal(t, g.ID, resp.AccessGrant.ID)
			require.NotNil(t, resp.VisitorName)
			assert.Equal(t, "Juan", *resp.VisitorName)
			assert.Equal(t, 1, w.repo.count("TryMarkGrantUsed"))
			assert.Equal(t, w.userID, w.repo.usedByArgs[0])
			s := w.repo.snapshot(g.ID)
			assert.Equal(t, StatusUsed, s.Status)
			require.NotNil(t, s.UsedBy)
			assert.Equal(t, w.userID, *s.UsedBy)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultAllowed, e.Result)
			require.NotNil(t, e.ResourceID)
			assert.Equal(t, g.ID, *e.ResourceID)
			ev := waitEvent(t, *n)
			assert.Equal(t, notifier.CategoryVisitor, ev.Category)
			assert.Equal(t, eventGrantValidated, ev.Data["event"])
			assert.Equal(t, []uuid.UUID{member}, ev.UserIDs)
		})
	}

	preAuthCases := []struct {
		name string
		id   string
	}{
		{
			name: "VA-08b should consume the PRE_AUTH grant when the visitor id matches an active grant",
			id:   "1010",
		},
	}
	for _, tc := range preAuthCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) {
				g.Method = MethodPreAuth
				g.QRCodeHash = nil
				g.VisitorIDNumber = testutil.Ptr(tc.id)
			})

			resp, err := w.svc.ValidateAccess(w.ctx(), preReq(tc.id))

			require.NoError(t, err)
			assert.True(t, resp.Valid)
			assert.Equal(t, g.ID, resp.AccessGrant.ID)
			assert.Equal(t, StatusUsed, w.repo.snapshot(g.ID).Status, "el pase PRE_AUTH debe quedar USED")
		})
	}
}

// Caso VA-09 · USED en/antes/después de ventana
// Técnica: Transición de estados, Tabla de decisión.
// Entrada: 3 ventanas
// Debe hacer / esperado: ALREADY_USED ×3; TryMark 0
func TestVA09_PaseUsadoEsAlreadyUsed(t *testing.T) {
	now := time.Now()
	hour := time.Hour
	testCases := []struct {
		name  string
		from  time.Time
		until time.Time
	}{
		{
			name:  "VA-09a should return ALREADY_USED when the used grant is inside its window",
			from:  now.Add(-hour),
			until: now.Add(hour),
		},
		{
			name:  "VA-09b should return ALREADY_USED when the used grant is before its window",
			from:  now.Add(hour),
			until: now.Add(2 * hour),
		},
		{
			name:  "VA-09c should return ALREADY_USED when the used grant window already ended",
			from:  now.Add(-2 * hour),
			until: now.Add(-hour),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) {
				g.Status = StatusUsed
				g.ValidFrom = testutil.Ptr(tc.from)
				g.ValidUntil = testutil.Ptr(tc.until)
			})

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			assertDenied(t, resp, err, ReasonAlreadyUsed)
			assert.Zero(t, w.repo.count("TryMarkGrantUsed"))
			e := w.aud.Only(t)
			assert.Equal(t, "status USED", e.Reason)
			assert.Equal(t, audit.ResultDenied, e.Result)
		})
	}
}

// Caso VA-10 · CANCELLED
// Técnica: Transición de estados.
// Entrada: —
// Debe hacer / esperado: CANCELLED; sin cambios
func TestVA10_PaseCanceladoEsCancelled(t *testing.T) {
	testCases := []struct {
		name           string
		status         string
		expectedReason string
	}{
		{
			name:           "should return CANCELLED without consuming the grant when it was cancelled",
			status:         StatusCancelled,
			expectedReason: ReasonCancelled,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.Status = tc.status })

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			assertDenied(t, resp, err, tc.expectedReason)
			assert.Zero(t, w.repo.count("TryMarkGrantUsed"))
			assert.Equal(t, StatusCancelled, w.repo.snapshot(g.ID).Status, "un pase cancelado no debe cambiar de estado")
		})
	}
}

// Caso VA-13a · antes de valid_from (partición)
// Técnica: Partición en clases de equivalencia.
// Entrada: from=now+1 h
// Debe hacer / esperado: NOT_YET_VALID con fechas; no consume
// Los límites exactos from-1ns / from / from+1ns requieren reloj inyectable (R1): no implementados.
func TestVA13_AntesDeValidFromEsNotYetValid(t *testing.T) {
	testCases := []struct {
		name           string
		fromIn         time.Duration
		untilIn        time.Duration
		expectedReason string
		expectedAudit  string
	}{
		{
			name:           "should return NOT_YET_VALID with the window and not consume when now is before valid_from",
			fromIn:         time.Hour,
			untilIn:        2 * time.Hour,
			expectedReason: ReasonNotYetValid,
			expectedAudit:  "not yet valid",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			from, until := time.Now().Add(tc.fromIn), time.Now().Add(tc.untilIn)
			g := w.grant(func(g *AccessGrant) { g.ValidFrom, g.ValidUntil = &from, &until })

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			assertDenied(t, resp, err, tc.expectedReason)
			require.NotNil(t, resp.ValidFrom)
			assert.True(t, resp.ValidFrom.Equal(from))
			require.NotNil(t, resp.ValidUntil)
			assert.True(t, resp.ValidUntil.Equal(until))
			assert.Zero(t, w.repo.count("TryMarkGrantUsed"))
			assert.Equal(t, StatusActive, w.repo.snapshot(g.ID).Status, "un pase aun no vigente no debe consumirse")
			assert.Equal(t, tc.expectedAudit, w.aud.Only(t).Reason)
		})
	}
}

// Caso VA-14b · después de valid_until (partición)
// Técnica: Partición en clases de equivalencia.
// Entrada: until=now−1 h
// Debe hacer / esperado: EXPIRED con fechas; estado sigue ACTIVE
// El calculo EXPIRED no se persiste. Límites exactos: no implementados (R1).
func TestVA14_DespuesDeValidUntilEsExpiredYNoSeEscribe(t *testing.T) {
	testCases := []struct {
		name           string
		fromAgo        time.Duration
		untilAgo       time.Duration
		expectedReason string
		expectedAudit  string
	}{
		{
			name:           "should return EXPIRED without writing to the database when now is after valid_until",
			fromAgo:        2 * time.Hour,
			untilAgo:       time.Hour,
			expectedReason: ReasonExpired,
			expectedAudit:  "expired",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			from, until := time.Now().Add(-tc.fromAgo), time.Now().Add(-tc.untilAgo)
			g := w.grant(func(g *AccessGrant) { g.ValidFrom, g.ValidUntil = &from, &until })

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			assertDenied(t, resp, err, tc.expectedReason)
			require.NotNil(t, resp.ValidUntil)
			assert.True(t, resp.ValidUntil.Equal(until))
			assert.Equal(t, StatusActive, w.repo.snapshot(g.ID).Status, "EXPIRED es calculado: no se escribe en BD")
			assert.Zero(t, w.repo.count("TryMarkGrantUsed"))
			assert.Equal(t, tc.expectedAudit, w.aud.Only(t).Reason)
		})
	}
}

// Caso VA-15 · sin ventana
// Técnica: Partición en clases de equivalencia.
// Entrada: from/until nil
// Debe hacer / esperado: válido
func TestVA15_SinVentanaEsValido(t *testing.T) {
	testCases := []struct {
		name           string
		expectedStatus string
	}{
		{
			name:           "should be valid and consume the grant when it has no window",
			expectedStatus: StatusUsed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.ValidFrom, g.ValidUntil = nil, nil })

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			require.NoError(t, err)
			assert.True(t, resp.Valid)
			assert.Equal(t, tc.expectedStatus, w.repo.snapshot(g.ID).Status)
		})
	}
}

// Caso VA-16 · doble escaneo simultáneo
// Técnica: Transición de estados, Adivinación de errores.
// Entrada: 2 goroutines + barrera, memRepo atómico
// Debe hacer / esperado: exactamente 1 Valid y 1 ALREADY_USED; estado USED
// Dos goroutines liberadas por una barrera; memRepo.TryMarkGrantUsed es atómico. Correr con -race -count=50.
func TestVA16_DobleEscaneoSimultaneoSoloUnoGana(t *testing.T) {
	testCases := []struct {
		name           string
		scans          int
		expectedValid  int
		expectedUsed   int
		expectedStatus string
	}{
		{
			name:           "should let exactly one scan win and mark the other ALREADY_USED when two scans race",
			scans:          2,
			expectedValid:  1,
			expectedUsed:   1,
			expectedStatus: StatusUsed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(nil)
			start := make(chan struct{})
			resps := make([]*ValidateAccessResponse, tc.scans)
			errs := make([]error, tc.scans)
			var wg sync.WaitGroup
			for i := 0; i < tc.scans; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					resps[i], errs[i] = w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))
				}()
			}

			close(start)
			wg.Wait()

			valid, used := 0, 0
			for i := range resps {
				require.NoError(t, errs[i], "goroutine %d", i)
				require.NotNil(t, resps[i])
				switch {
				case resps[i].Valid:
					valid++
				case resps[i].Reason == ReasonAlreadyUsed:
					used++
				}
			}
			assert.Equal(t, tc.expectedValid, valid)
			assert.Equal(t, tc.expectedUsed, used)
			assert.Equal(t, tc.expectedStatus, w.repo.snapshot(g.ID).Status)
		})
	}
}

// Caso VA-16b · pérdida determinista
// Técnica: Tabla de decisión.
// Entrada: TryMark→false
// Debe hacer / esperado: ALREADY_USED sin datos; auditoría "already used"
func TestVA16b_TryMarkPierdeEsAlreadyUsed(t *testing.T) {
	testCases := []struct {
		name           string
		expectedReason string
		expectedAudit  string
	}{
		{
			name:           "should return ALREADY_USED without grant data when another scan wins the consumption",
			expectedReason: ReasonAlreadyUsed,
			expectedAudit:  "already used",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.repo.loseTryMark = true
			g := w.grant(nil)

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			assertDenied(t, resp, err, tc.expectedReason)
			assert.Nil(t, resp.AccessGrant, "no debe revelar datos del pase")
			assert.Nil(t, resp.UnitName)
			e := w.aud.Only(t)
			assert.Equal(t, tc.expectedAudit, e.Reason)
			assert.Equal(t, audit.ResultDenied, e.Result)
		})
	}
}

// Caso VA-17 · error al consumir
// Técnica: Tabla de decisión.
// Entrada: TryMark→error
// Debe hacer / esperado: error envuelto "failed to mark grant as used"; sin ALLOWED
func TestVA17_ErrorAlConsumirNoPermiteElAcceso(t *testing.T) {
	boom := errors.New("tx aborted")
	testCases := []struct {
		name        string
		err         error
		expectedMsg string
	}{
		{
			name:        "should return the wrapped error and never audit ALLOWED when marking the grant as used fails",
			err:         boom,
			expectedMsg: "failed to mark grant as used",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.repo.errOn["TryMarkGrantUsed"] = tc.err
			g := w.grant(nil)

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			assert.Nil(t, resp)
			assert.ErrorIs(t, err, tc.err)
			assert.ErrorContains(t, err, tc.expectedMsg)
			for _, e := range w.aud.All() {
				assert.NotEqual(t, audit.ResultAllowed, e.Result, "no debe auditarse ALLOWED")
			}
		})
	}
}

// Caso VA-18 · multiuso
// Técnica: Tabla de decisión.
// Entrada: single_use=false ×2
// Debe hacer / esperado: ambas Valid; TryMark 0; sigue ACTIVE
func TestVA18_MultiusoNoSeConsume(t *testing.T) {
	testCases := []struct {
		name           string
		validations    int
		expectedStatus string
	}{
		{
			name:           "should stay ACTIVE and never mark it as used when a multi-use grant is validated twice",
			validations:    2,
			expectedStatus: StatusActive,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.SingleUse = false })

			for i := 0; i < tc.validations; i++ {
				resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

				require.NoError(t, err, "validacion %d", i)
				assert.True(t, resp.Valid, "validacion %d", i)
			}

			assert.Zero(t, w.repo.count("TryMarkGrantUsed"))
			assert.Equal(t, tc.expectedStatus, w.repo.snapshot(g.ID).Status)
		})
	}
}

// Caso VA-19 · PRE_AUTH sin cédula
// Técnica: Tabla de decisión, Valores límite.
// Entrada: nil, ""
// Debe hacer / esperado: ErrVisitorIDRequired; repo sin llamadas
func TestVA19_PreAuthSinCedula(t *testing.T) {
	empty := ""
	testCases := []struct {
		name    string
		request ValidateAccessRequest
	}{
		{
			name:    "VA-19a should return ErrVisitorIDRequired when the visitor id is nil",
			request: ValidateAccessRequest{Method: MethodPreAuth},
		},
		{
			name:    "VA-19b should return ErrVisitorIDRequired when the visitor id is empty",
			request: ValidateAccessRequest{Method: MethodPreAuth, VisitorIDNumber: &empty},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.repo = noCallsRepo{t}

			resp, err := w.svc.ValidateAccess(w.ctx(), tc.request)

			assert.ErrorIs(t, err, ErrVisitorIDRequired)
			assert.Nil(t, resp)
			assert.Equal(t, audit.ResultDenied, w.aud.Only(t).Result)
		})
	}
}

// Caso VA-20 · cédula sin pase
// Técnica: Tabla de decisión.
// Entrada: pases de otra cédula/otro complejo
// Debe hacer / esperado: NO_AUTHORIZATION
func TestVA20_CedulaSinPaseEsNoAuthorization(t *testing.T) {
	testCases := []struct {
		name           string
		expectedReason string
		expectedAudit  string
	}{
		{
			name:           "should return NO_AUTHORIZATION when the only grants belong to another id or another complex",
			expectedReason: ReasonNoAuthorization,
			expectedAudit:  "no active authorization for visitor ID",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			// Un pase de OTRA cédula y otro de otro complejo no deben contar.
			w.grant(func(g *AccessGrant) { g.Method = MethodPreAuth; g.VisitorIDNumber = testutil.Ptr("999") })
			w.grant(func(g *AccessGrant) {
				g.Method = MethodPreAuth
				g.VisitorIDNumber = testutil.Ptr("123")
				g.ComplexID = uuid.New()
			})

			resp, err := w.svc.ValidateAccess(w.ctx(), preReq("123"))

			assertDenied(t, resp, err, tc.expectedReason)
			assert.Equal(t, tc.expectedAudit, w.aud.Only(t).Reason)
		})
	}
}

// Caso VA-21 · varios pases, uno vigente (no el más nuevo)
// Técnica: Partición en clases de equivalencia.
// Entrada: [futuro nuevo, vigente]
// Debe hacer / esperado: elige el vigente y lo consume
func TestVA21_VariosPasesEligeElVigente(t *testing.T) {
	testCases := []struct {
		name           string
		expectedStatus string
	}{
		{
			name:           "should pick and consume the current grant when the newest one is still in the future",
			expectedStatus: StatusUsed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			now := time.Now()
			preGrant(w, now.Add(time.Hour), now.Add(2*time.Hour), now.Add(-time.Minute)) // futuro, el más nuevo
			current := preGrant(w, now.Add(-time.Hour), now.Add(time.Hour), now.Add(-time.Hour))

			resp, err := w.svc.ValidateAccess(w.ctx(), preReq("555"))

			require.NoError(t, err)
			assert.True(t, resp.Valid)
			assert.Equal(t, current.ID, resp.AccessGrant.ID, "debia elegir el pase vigente")
			assert.Equal(t, tc.expectedStatus, w.repo.snapshot(current.ID).Status)
		})
	}
}

// Caso VA-22 · varios, ninguno vigente
// Técnica: Partición en clases de equivalencia.
// Entrada: [vencido nuevo, futuro]
// Debe hacer / esperado: reporta el más nuevo (EXPIRED con su fecha)
func TestVA22_NingunoVigenteReportaElMasNuevo(t *testing.T) {
	testCases := []struct {
		name           string
		expectedReason string
	}{
		{
			name:           "should report the newest grant as EXPIRED with its date when none is current",
			expectedReason: ReasonExpired,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			now := time.Now()
			newest := preGrant(w, now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Minute)) // vencido, el más nuevo
			preGrant(w, now.Add(time.Hour), now.Add(2*time.Hour), now.Add(-time.Hour))                 // futuro

			resp, err := w.svc.ValidateAccess(w.ctx(), preReq("555"))

			assertDenied(t, resp, err, tc.expectedReason)
			require.NotNil(t, resp.ValidUntil)
			assert.True(t, resp.ValidUntil.Equal(*newest.ValidUntil), "debe reportar el pase más nuevo")
		})
	}
}

// Caso VA-25 · falla nombre de unidad
// Técnica: Adivinación de errores.
// Entrada: GetUnitName→error
// Debe hacer / esperado: Valid=true, UnitName nil
func TestVA25_FallaElNombreDeLaUnidadNoBloqueaElAcceso(t *testing.T) {
	testCases := []struct {
		name    string
		unitErr error
	}{
		{
			name:    "should be valid with a nil unit name and keep the unit id when the directory fails",
			unitErr: errors.New("directory down"),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.UnitErr = tc.unitErr
			w.build()
			g := w.grant(nil)

			resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))

			require.NoError(t, err)
			assert.True(t, resp.Valid)
			assert.Nil(t, resp.UnitName)
			require.NotNil(t, resp.UnitID, "UnitID debe seguir presente")
			assert.Equal(t, w.unitID, *resp.UnitID)
		})
	}
}

// Caso VA-26 · falla el auditor
// Técnica: Adivinación de errores.
// Entrada: auditor→error
// Debe hacer / esperado: respuesta idéntica a la del caso sin fallo
func TestVA26_FalloDelAuditorNoAfectaLaRespuesta(t *testing.T) {
	testCases := []struct {
		name           string
		auditErr       error
		expectedAudits int
	}{
		{
			name:           "should answer exactly like the no-failure case when the auditor fails",
			auditErr:       errors.New("audit db down"),
			expectedAudits: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			run := func(auditErr error) (*ValidateAccessResponse, *spy.Auditor) {
				w := newWorld()
				w.aud.Err = auditErr
				g := w.grant(func(g *AccessGrant) {
					g.ID = uuid.MustParse("00000000-0000-0000-0000-0000000000aa")
					hash := "qr-fijo"
					g.QRCodeHash = &hash
				})
				resp, err := w.svc.ValidateAccess(w.ctx(), qrReq(*g.QRCodeHash))
				require.NoError(t, err)
				return resp, w.aud
			}
			// Los UnitID/ventanas difieren entre mundos (ids aleatorios); se compara lo observable por el guardia.
			signature := func(r *ValidateAccessResponse) string {
				return fmt.Sprintf("%v|%s|%s|%s|%s|%s|%s", r.Valid, r.Message, r.Reason, *r.UnitName, r.AccessGrant.ID, *r.VisitorName, *r.VisitorType)
			}

			base, _ := run(nil)
			failing, aud := run(tc.auditErr)

			assert.Len(t, aud.All(), tc.expectedAudits, "el auditor debia intentarse una vez")
			assert.True(t, base.Valid)
			assert.Equal(t, signature(base), signature(failing), "la respuesta debe ser identica")
		})
	}
}

func qrReq(code string) ValidateAccessRequest {
	return ValidateAccessRequest{Method: MethodQR, QRCode: &code}
}

func preReq(id string) ValidateAccessRequest {
	return ValidateAccessRequest{Method: MethodPreAuth, VisitorIDNumber: &id}
}

func assertDenied(t *testing.T, resp *ValidateAccessResponse, err error, reason string) {
	t.Helper()
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.False(t, resp.Valid)
	assert.Equal(t, reason, resp.Reason)
}

func preGrant(w *world, from, until time.Time, created time.Time) AccessGrant {
	return w.grant(func(g *AccessGrant) {
		g.Method, g.QRCodeHash, g.VisitorIDNumber = MethodPreAuth, nil, testutil.Ptr("555")
		g.ValidFrom, g.ValidUntil, g.CreatedAt = &from, &until, created
	})
}
