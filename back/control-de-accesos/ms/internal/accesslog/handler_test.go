package accesslog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"controldeaccesos/internal/audit"
	"controldeaccesos/internal/platform/middleware"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Caso AL-05a · created=true ENTRY
// Técnica: Transición de estados.
// Debe hacer / esperado: 201; auditoría access_log.entry ALLOWED con actor, complejo, recurso, IP
// y correlación
// auditoría access_log.entry ALLOWED (con IP y correlación del middleware de metadatos).
func TestCreate_AL05a(t *testing.T) {
	testCases := []struct {
		name                string
		expectedStatus      int
		expectedAction      string
		expectedIP          string
		expectedCorrelation string
	}{
		{
			name:                "should return 201 and audit access_log.entry as ALLOWED when the movement is new",
			expectedStatus:      http.StatusCreated,
			expectedAction:      "access_log.entry",
			expectedIP:          "10.1.2.3",
			expectedCorrelation: "corr-1",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.createLog, f.repo.createCreated = sampleLog(MovementEntry, ResultAuthorized), true
			// WithRequestMeta es una funcion pura sin E/S: se usa real (supuesto declarado).
			h := middleware.WithRequestMeta(http.HandlerFunc(f.h.Create))
			body, _ := json.Marshal(createBody(uuid.New(), MovementEntry, ResultAuthorized))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/access-logs", bytes.NewReader(body)).WithContext(f.ctx())
			req.RemoteAddr = "10.1.2.3:5555"
			req.Header.Set("X-Correlation-ID", "corr-1")
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			assert.True(t, decode(t, rec).Success)
			require.Len(t, f.aud.entries, 1)
			e := f.aud.entries[0]
			assert.Equal(t, tc.expectedAction, e.Action)
			assert.Equal(t, audit.ResultAllowed, e.Result)
			assert.Equal(t, "access_log", e.ResourceType)
			require.NotNil(t, e.ActorID)
			assert.Equal(t, f.userID, *e.ActorID)
			require.NotNil(t, e.ComplexID)
			assert.Equal(t, f.complexID, *e.ComplexID)
			require.NotNil(t, e.ResourceID)
			assert.Equal(t, f.repo.createLog.ID, *e.ResourceID)
			assert.Equal(t, tc.expectedIP, e.IPAddress)
			assert.Equal(t, tc.expectedCorrelation, e.CorrelationID)
			assert.Equal(t, f.complexID, f.repo.gotComplexID, "el repo debe recibir complejo del contexto")
			assert.Equal(t, f.userID, f.repo.gotRegistered, "el repo debe recibir usuario del contexto")
		})
	}
}

// Caso AL-05b · técnica: PE · condición: ATTEMPT DENIED → 201 y auditoría DENIED con acción access_log.attempt.
func TestCreate_AL05b(t *testing.T) {
	testCases := []struct {
		name           string
		movement       string
		result         string
		expectedAction string
		expectedResult string
	}{
		{
			name:           "should return 201 and audit access_log.attempt as DENIED when an attempt is denied",
			movement:       MovementAttempt,
			result:         ResultDenied,
			expectedAction: "access_log.attempt",
			expectedResult: audit.ResultDenied,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.createLog, f.repo.createCreated = sampleLog(tc.movement, tc.result), true

			rec := f.do(t, f.ctx(), f.h.Create, http.MethodPost, "/x", createBody(uuid.New(), tc.movement, tc.result))

			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			require.Len(t, f.aud.entries, 1)
			assert.Equal(t, tc.expectedResult, f.aud.entries[0].Result)
			assert.Equal(t, tc.expectedAction, f.aud.entries[0].Action)
		})
	}
}

// Caso AL-05c · client_id repetido
// Técnica: Transición de estados.
// Debe hacer / esperado: 200, cuerpo original, 0 auditorías
// original y CERO auditorías (la interacción nula ES el comportamiento: idempotencia).
func TestCreate_AL05c(t *testing.T) {
	testCases := []struct {
		name           string
		expectedStatus int
		expectedAudits int
	}{
		{
			name:           "should return 200 with the original log and no audit when the client_id is repeated",
			expectedStatus: http.StatusOK,
			expectedAudits: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			orig := sampleLog(MovementEntry, ResultAuthorized)
			f.repo.createLog, f.repo.createCreated = orig, false

			rec := f.do(t, f.ctx(), f.h.Create, http.MethodPost, "/x", createBody(orig.ClientID, MovementEntry, ResultAuthorized))

			require.Equal(t, tc.expectedStatus, rec.Code)
			var got AccessLog
			require.NoError(t, json.Unmarshal(decode(t, rec).Data, &got))
			assert.Equal(t, orig.ID, got.ID, "debe devolver el registro original")
			assert.Len(t, f.aud.entries, tc.expectedAudits, "un reintento idempotente no debe auditar")
		})
	}
}

// Caso AL-05d1/2 · occurred_at nil / provisto
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: repo recibe h.now() / el provisto
func TestCreate_AL05d(t *testing.T) {
	when := t0.Add(-2 * time.Hour)
	testCases := []struct {
		name             string
		occurredAt       *time.Time
		expectedOccurred time.Time
	}{
		{
			name:             "AL-05d1 should use the injected clock when occurred_at is nil",
			expectedOccurred: t0,
		},
		{
			name:             "AL-05d2 should keep the provided value when occurred_at is given",
			occurredAt:       &when,
			expectedOccurred: when,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.createLog, f.repo.createCreated = sampleLog(MovementEntry, ResultAuthorized), true
			body := createBody(uuid.New(), MovementEntry, ResultAuthorized)
			if tc.occurredAt != nil {
				body["occurred_at"] = tc.occurredAt.Format(time.RFC3339)
			}

			f.do(t, f.ctx(), f.h.Create, http.MethodPost, "/x", body)

			assert.True(t, f.repo.gotOccurredAt.Equal(tc.expectedOccurred), "occurredAt=%v, esperaba %v", f.repo.gotOccurredAt, tc.expectedOccurred)
		})
	}
}

// Caso AL-05e1-5 · sin complejo 422, sin usuario 401, usuario no-UUID 401, JSON malo 400, inválido
// 422
// Técnica: Tabla de decisión.
// Debe hacer / esperado: repo y auditor sin llamadas
// JSON malformado → 400, request inválido → 422); en todas el repo NO se llama.
func TestCreate_AL05e(t *testing.T) {
	f := newFixture()
	onlyUser := context.WithValue(context.Background(), middleware.UserIDKey, f.userID.String())
	onlyComplex := context.WithValue(context.Background(), middleware.ComplexIDKey, f.complexID.String())
	badUUID := context.WithValue(f.ctx(), middleware.UserIDKey, "no-es-uuid")
	valid := createBody(uuid.New(), MovementEntry, ResultAuthorized)
	invalid := createBody(uuid.New(), MovementEntry, ResultDenied)

	testCases := []struct {
		name           string
		ctx            context.Context
		body           any
		expectedStatus int
	}{
		{
			name:           "AL-05e1 should return 422 when the complex is missing",
			ctx:            onlyUser,
			body:           valid,
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:           "AL-05e2 should return 401 when the user is missing",
			ctx:            onlyComplex,
			body:           valid,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "AL-05e3 should return 401 when the user is not a uuid",
			ctx:            badUUID,
			body:           valid,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "AL-05e4 should return 400 when the json is malformed",
			ctx:            f.ctx(),
			body:           "{no-json",
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "AL-05e5 should return 422 when the request is invalid",
			ctx:            f.ctx(),
			body:           invalid,
			expectedStatus: http.StatusUnprocessableEntity,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.do(t, tc.ctx, f.h.Create, http.MethodPost, "/x", tc.body)

			assert.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			assert.Zero(t, f.repo.createCalls, "no debia llamarse al repo")
			assert.Empty(t, f.aud.entries, "no debia auditar")
		})
	}
}

// Caso AL-05f · técnica: PE · condición: sin auditor (nil) el alta funciona igual (auditoría opcional).
// Caso AL-05g · técnica: EG · condición: si la auditoría falla, la petición NO falla (best-effort) y se registra el error.
func TestCreate_AL05fg(t *testing.T) {
	testCases := []struct {
		name             string
		setup            func(f *fixture, spy *logSpy)
		expectedStatus   int
		expectedLogCount int
		expectedLogMsg   string
	}{
		{
			name:           "AL-05f should return 201 when there is no auditor",
			setup:          func(f *fixture, _ *logSpy) { f.h.auditor = nil },
			expectedStatus: http.StatusCreated,
		},
		{
			name: "AL-05g should return 201 and log the failure when the audit write fails",
			setup: func(f *fixture, spy *logSpy) {
				f.aud.err = errors.New("db caida")
				f.h.logger = slog.New(spy)
			},
			expectedStatus:   http.StatusCreated,
			expectedLogCount: 1,
			expectedLogMsg:   "audit write failed",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			spy := &logSpy{}
			tc.setup(f, spy)
			f.repo.createLog, f.repo.createCreated = sampleLog(MovementEntry, ResultAuthorized), true

			rec := f.do(t, f.ctx(), f.h.Create, http.MethodPost, "/x", createBody(uuid.New(), MovementEntry, ResultAuthorized))

			assert.Equal(t, tc.expectedStatus, rec.Code)
			require.Len(t, spy.msgs, tc.expectedLogCount)
			if tc.expectedLogMsg != "" {
				assert.Equal(t, tc.expectedLogMsg, spy.msgs[0])
			}
		})
	}
}

// Caso AL-06 · repo falla
// Técnica: Adivinación de errores.
// Debe hacer / esperado: 500 "An unexpected error occurred" sin filtrar causa; sin auditoría
func TestCreate_AL06(t *testing.T) {
	testCases := []struct {
		name            string
		repoErr         error
		expectedStatus  int
		expectedMessage string
		expectedAbsent  []string
	}{
		{
			name:            "should return a generic 500 without leaking the cause when the repository fails",
			repoErr:         errors.New(`pq: relation "access_logs" does not exist`),
			expectedStatus:  http.StatusInternalServerError,
			expectedMessage: "An unexpected error occurred",
			expectedAbsent:  []string{"access_logs", "pq:"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.createErr = tc.repoErr

			rec := f.do(t, f.ctx(), f.h.Create, http.MethodPost, "/x", createBody(uuid.New(), MovementEntry, ResultAuthorized))

			require.Equal(t, tc.expectedStatus, rec.Code)
			for _, absent := range tc.expectedAbsent {
				assert.NotContains(t, rec.Body.String(), absent)
			}
			assert.Equal(t, tc.expectedMessage, decode(t, rec).Error.Message)
			assert.Empty(t, f.aud.entries, "no debe auditar si el repo falla")
		})
	}
}

// Caso AL-07a1-7 · limit por defecto/0/1/500/501/abc/−1
// Técnica: Valores límite.
// Debe hacer / esperado: 100 al repo; inválidos 422 sin llamar al repo
func TestList_AL07a(t *testing.T) {
	testCases := []struct {
		name          string
		query         string
		valid         bool
		expectedLimit int
	}{
		{
			name:          "AL-07a1 should use limit 100 when no limit is given",
			query:         "",
			valid:         true,
			expectedLimit: 100,
		},
		{
			name:  "AL-07a2 should return 422 when limit is 0",
			query: "limit=0",
		},
		{
			name:          "AL-07a3 should accept limit 1 when it is the lower bound",
			query:         "limit=1",
			valid:         true,
			expectedLimit: 1,
		},
		{
			name:          "AL-07a4 should accept limit 500 when it is the upper bound",
			query:         "limit=500",
			valid:         true,
			expectedLimit: 500,
		},
		{
			name:  "AL-07a5 should return 422 when limit is 501",
			query: "limit=501",
		},
		{
			name:  "AL-07a6 should return 422 when limit is not a number",
			query: "limit=abc",
		},
		{
			name:  "AL-07a7 should return 422 when limit is negative",
			query: "limit=-1",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()

			rec := f.do(t, f.ctx(), f.h.List, http.MethodGet, "/x?"+tc.query, nil)

			if tc.valid {
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, 1, f.repo.listCalls)
				assert.Equal(t, tc.expectedLimit, f.repo.gotFilter.Limit)
				return
			}
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Zero(t, f.repo.listCalls, "422 sin llamar al repo")
			assert.True(t, hasFieldError(decode(t, rec), "limit"), "detalle debe senalar 'limit': %s", rec.Body.String())
		})
	}
}

// Caso AL-07b1-8 · filtros válidos llegan al repo; from/to mal formados, from≥to, enumerados
// inválidos
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: 422 por campo / filtro capturado
func TestList_AL07b(t *testing.T) {
	from := t0.Add(-time.Hour)
	to := t0
	enc := func(ts time.Time) string { return url.QueryEscape(ts.Format(time.RFC3339)) }

	testCases := []struct {
		name          string
		query         string
		expectedField string // "" = filtros válidos
	}{
		{
			name:  "AL-07b1 should pass the filters to the repository when they are valid",
			query: "from=" + enc(from) + "&to=" + enc(to) + "&movement=EXIT&result=AUTHORIZED&subject=VISITOR",
		},
		{
			name:          "AL-07b2 should return 422 on from when it is not RFC3339",
			query:         "from=ayer",
			expectedField: "from",
		},
		{
			name:          "AL-07b3 should return 422 on to when it is not RFC3339",
			query:         "to=2026-13-45",
			expectedField: "to",
		},
		{
			name:          "AL-07b4 should return 422 on to when from equals to",
			query:         "from=" + enc(t0) + "&to=" + enc(t0),
			expectedField: "to",
		},
		{
			name:          "AL-07b5 should return 422 on to when from is after to",
			query:         "from=" + enc(t0) + "&to=" + enc(from),
			expectedField: "to",
		},
		{
			name:          "AL-07b6 should return 422 on movement when it is invalid",
			query:         "movement=IN",
			expectedField: "movement",
		},
		{
			name:          "AL-07b7 should return 422 on result when it is invalid",
			query:         "result=OK",
			expectedField: "result",
		},
		{
			name:          "AL-07b8 should return 422 on subject when it is invalid",
			query:         "subject=ROBOT",
			expectedField: "subject",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.listOut = []*AccessLog{sampleLog(MovementExit, ResultAuthorized)}

			rec := f.do(t, f.ctx(), f.h.List, http.MethodGet, "/x?"+tc.query, nil)

			if tc.expectedField != "" {
				assert.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
				assert.True(t, hasFieldError(decode(t, rec), tc.expectedField), "detalle debe senalar %q: %s", tc.expectedField, rec.Body.String())
				assert.Zero(t, f.repo.listCalls, "el repo no debia llamarse")
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			g := f.repo.gotFilter
			require.NotNil(t, g.From)
			assert.True(t, g.From.Equal(from))
			require.NotNil(t, g.To)
			assert.True(t, g.To.Equal(to))
			assert.Equal(t, MovementExit, g.Movement)
			assert.Equal(t, ResultAuthorized, g.Result)
			assert.Equal(t, SubjectVisitor, g.Subject)
			assert.Equal(t, f.complexID, f.repo.gotComplexID, "el listado debe acotarse al complejo del contexto")
			var logs []*AccessLog
			require.NoError(t, json.Unmarshal(decode(t, rec).Data, &logs))
			assert.Len(t, logs, 1)
		})
	}
}

// Caso AL-07c · List sin complejo / repo falla
// Técnica: Tabla de decisión, Adivinación de errores.
// Debe hacer / esperado: 422 / 500
func TestList_AL07c(t *testing.T) {
	testCases := []struct {
		name              string
		ctx               func(f *fixture) context.Context
		repoErr           error
		expectedStatus    int
		expectedRepoCalls int
	}{
		{
			name:           "should return 422 without calling the repository when the complex is missing",
			ctx:            func(*fixture) context.Context { return context.Background() },
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:              "should return 500 when the repository fails",
			ctx:               func(f *fixture) context.Context { return f.ctx() },
			repoErr:           errors.New("boom"),
			expectedStatus:    http.StatusInternalServerError,
			expectedRepoCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.listErr = tc.repoErr

			rec := f.do(t, tc.ctx(f), f.h.List, http.MethodGet, "/x", nil)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedRepoCalls, f.repo.listCalls)
		})
	}
}

// Caso AL-10 · trim
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: " Ana "→"Ana", "\tA-101 "→"A-101"
func TestCreate_AL10(t *testing.T) {
	testCases := []struct {
		name                string
		visitorName         string
		unitLabel           string
		expectedVisitorName string
		expectedUnitLabel   string
	}{
		{
			name:                "should trim surrounding whitespace before saving when names have spaces and tabs",
			visitorName:         " Ana ",
			unitLabel:           "\tA-101  ",
			expectedVisitorName: "Ana",
			expectedUnitLabel:   "A-101",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.createLog, f.repo.createCreated = sampleLog(MovementEntry, ResultAuthorized), true
			body := createBody(uuid.New(), MovementEntry, ResultAuthorized)
			body["visitor_name"] = tc.visitorName
			body["unit_label"] = tc.unitLabel

			rec := f.do(t, f.ctx(), f.h.Create, http.MethodPost, "/x", body)

			require.Equal(t, http.StatusCreated, rec.Code)
			assert.Equal(t, tc.expectedVisitorName, f.repo.gotReq.VisitorName)
			assert.Equal(t, tc.expectedUnitLabel, f.repo.gotReq.UnitLabel)
		})
	}
}

// t0 es el reloj fijo inyectado en h.now (sin tocar produccion: el campo ya existe).
var t0 = time.Date(2026, 11, 25, 15, 0, 0, 0, time.UTC)

// stubLogRepo es un STUB + SPY de accesslog.Repository: devuelve valores
// configurables (log, created, err) y captura los argumentos con que se le llama.
// Supuesto: el repositorio real aplica la idempotencia por (complex_id, client_id)
// y devuelve created=false en el reintento; aqui solo se simula esa salida.
type stubLogRepo struct {
	// salidas configurables
	createLog     *AccessLog
	createCreated bool
	createErr     error
	listOut       []*AccessLog
	listErr       error
	residentLog   *AccessLog
	residentNew   bool
	residentErr   error
	historyOut    []*AccessLog
	historyErr    error
	presenceOut   []*Presence
	presenceErr   error

	// capturas (spy)
	createCalls   int
	gotComplexID  uuid.UUID
	gotRegistered uuid.UUID
	gotReq        CreateRequest
	gotOccurredAt time.Time
	listCalls     int
	gotFilter     ListFilter
	residentCalls int
	gotResidentRq ResidentMovementRequest
	gotResidentID uuid.UUID
	historyCalls  int
	gotLimit      int
	presenceCalls int
}

func (s *stubLogRepo) Create(_ context.Context, complexID, registeredBy uuid.UUID, req CreateRequest, occurredAt time.Time) (*AccessLog, bool, error) {
	s.createCalls++
	s.gotComplexID, s.gotRegistered, s.gotReq, s.gotOccurredAt = complexID, registeredBy, req, occurredAt
	return s.createLog, s.createCreated, s.createErr
}

func (s *stubLogRepo) List(_ context.Context, complexID uuid.UUID, f ListFilter) ([]*AccessLog, error) {
	s.listCalls++
	s.gotComplexID, s.gotFilter = complexID, f
	return s.listOut, s.listErr
}

func (s *stubLogRepo) CreateResidentMovement(_ context.Context, complexID, userID uuid.UUID, req ResidentMovementRequest) (*AccessLog, bool, error) {
	s.residentCalls++
	s.gotComplexID, s.gotResidentID, s.gotResidentRq = complexID, userID, req
	return s.residentLog, s.residentNew, s.residentErr
}

func (s *stubLogRepo) ResidentHistory(_ context.Context, complexID, userID uuid.UUID, limit int) ([]*AccessLog, error) {
	s.historyCalls++
	s.gotComplexID, s.gotResidentID, s.gotLimit = complexID, userID, limit
	return s.historyOut, s.historyErr
}

func (s *stubLogRepo) Presence(_ context.Context, complexID uuid.UUID) ([]*Presence, error) {
	s.presenceCalls++
	s.gotComplexID = complexID
	return s.presenceOut, s.presenceErr
}

// spyAuditor es un SPY de Auditor: registra cada entrada escrita y puede devolver
// un error fijo (para probar que la auditoria es "best effort").
type spyAuditor struct {
	entries []audit.Entry
	err     error
}

func (a *spyAuditor) Write(_ context.Context, e audit.Entry) error {
	a.entries = append(a.entries, e)
	return a.err
}

// logSpy es un slog.Handler SPY que captura los mensajes registrados.
type logSpy struct{ msgs []string }

func (l *logSpy) Enabled(context.Context, slog.Level) bool { return true }
func (l *logSpy) Handle(_ context.Context, r slog.Record) error {
	l.msgs = append(l.msgs, r.Message)
	return nil
}
func (l *logSpy) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logSpy) WithGroup(string) slog.Handler      { return l }

// dummyLogger es un DUMMY: llena la firma de NewHandler sin verificarse.
func dummyLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type fixture struct {
	h         *Handler
	repo      *stubLogRepo
	aud       *spyAuditor
	complexID uuid.UUID
	userID    uuid.UUID
}

func newFixture() *fixture {
	repo := &stubLogRepo{}
	aud := &spyAuditor{}
	h := NewHandler(repo, aud, dummyLogger())
	h.now = func() time.Time { return t0 }
	return &fixture{h: h, repo: repo, aud: aud, complexID: uuid.New(), userID: uuid.New()}
}

// ctx arma el contexto que dejaria el middleware de autenticacion (valores, no dependencias).
func (f *fixture) ctx() context.Context {
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, f.userID.String())
	return context.WithValue(ctx, middleware.ComplexIDKey, f.complexID.String())
}

func (f *fixture) do(t *testing.T, ctx context.Context, handler http.HandlerFunc, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, rd).WithContext(ctx)
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &e), "cuerpo no es JSON: %s", rec.Body.String())
	return e
}

func sampleLog(movement, result string) *AccessLog {
	return &AccessLog{
		ID: uuid.New(), ClientID: uuid.New(), Movement: movement, Result: result,
		VisitorName: "Ana", UnitLabel: "A-101", OccurredAt: t0,
	}
}

func createBody(clientID uuid.UUID, movement, result string) map[string]any {
	return map[string]any{
		"client_id": clientID.String(), "movement": movement, "result": result,
		"visitor_name": "Ana", "unit_label": "A-101",
	}
}

func complexKey() any { return middleware.ComplexIDKey }

func newSpyLogger(h slog.Handler) *slog.Logger { return slog.New(h) }

// hasFieldError dice si la respuesta 422 senala el campo en details.field_errors.
func hasFieldError(e envelope, field string) bool {
	fe, ok := e.Error.Details["field_errors"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = fe[field]
	return ok
}
