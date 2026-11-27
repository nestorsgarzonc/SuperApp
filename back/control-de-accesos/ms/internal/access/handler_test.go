package access

// C4 — Handler HTTP de pases. Dobles: stubService (stub + logs: un campo func
// por método y contador de llamadas). Reales: platform/errors, getters de
// middleware y chi (funciones puras sin E/S). Peticiones con httptest.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apperr "controldeaccesos/internal/platform/errors"
	"controldeaccesos/internal/qrsystem"
	"controldeaccesos/internal/testutil"
)

// Caso AH-01 · mapeo de errores en Validate (a–g)
// Técnica: Tabla de decisión.
// Entrada: ComplexIDRequired; QRCodeRequired; VisitorIDRequired; Unsupported envuelto; otro; JSON
// malformado; request al servicio
// Debe hacer / esperado: 422 con X-Complex-ID / body; 500 sin filtrar la causa; 400 sin llamar al
// servicio; request decodificado llega al servicio
func TestValidateAccessGrant_AH01(t *testing.T) {
	testCases := []struct {
		name            string
		body            string
		serviceErr      error
		expectedStatus  int
		expectedCode    apperr.ErrorCode
		expectedField   string
		expectedInMsg   string
		expectedAbsent  []string
		expectedService int
	}{
		{
			name:            "AH-01a should return 422 on X-Complex-ID when the complex id is required",
			body:            `{"method":"QR"}`,
			serviceErr:      ErrComplexIDRequired,
			expectedStatus:  422,
			expectedCode:    apperr.ErrCodeValidationFailed,
			expectedField:   "X-Complex-ID",
			expectedInMsg:   "Missing or invalid complex ID",
			expectedService: 1,
		},
		{
			name:            "AH-01b should return 422 on body when the QR code is required",
			body:            `{"method":"QR"}`,
			serviceErr:      ErrQRCodeRequired,
			expectedStatus:  422,
			expectedCode:    apperr.ErrCodeValidationFailed,
			expectedField:   "body",
			expectedInMsg:   ErrQRCodeRequired.Error(),
			expectedService: 1,
		},
		{
			name:            "AH-01c should return 422 on body when the visitor id is required",
			body:            `{"method":"QR"}`,
			serviceErr:      ErrVisitorIDRequired,
			expectedStatus:  422,
			expectedCode:    apperr.ErrCodeValidationFailed,
			expectedField:   "body",
			expectedInMsg:   ErrVisitorIDRequired.Error(),
			expectedService: 1,
		},
		{
			name:            "AH-01d should return 422 on body when the unsupported method error is wrapped",
			body:            `{"method":"QR"}`,
			serviceErr:      fmt.Errorf("%w: FACE", ErrUnsupportedMethod),
			expectedStatus:  422,
			expectedCode:    apperr.ErrCodeValidationFailed,
			expectedField:   "body",
			expectedInMsg:   "FACE",
			expectedService: 1,
		},
		{
			name:            "AH-01e should return a generic 500 without the cause when the error is unknown",
			body:            `{}`,
			serviceErr:      errors.New("pq: connection refused to 10.0.0.5"),
			expectedStatus:  500,
			expectedCode:    apperr.ErrCodeInternalError,
			expectedAbsent:  []string{"pq:", "10.0.0.5"},
			expectedService: 1,
		},
		{
			name:           "AH-01f should return 400 and not call the service when the json is malformed",
			body:           `{"method":`,
			expectedStatus: 400,
			expectedCode:   apperr.ErrCodeBadRequest,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			if tc.expectedService > 0 {
				s.validateAccess = func(context.Context, ValidateAccessRequest) (*ValidateAccessResponse, error) {
					return nil, tc.serviceErr
				}
			}

			rec := do(NewHandler(s).ValidateAccessGrant, "POST", "/validate", tc.body, context.Background(), nil)

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
			assert.Equal(t, tc.expectedService, s.total())
			if tc.expectedField != "" {
				assert.Contains(t, strings.Join(fieldErrs(t, rec, tc.expectedField), "|"), tc.expectedInMsg)
			}
			for _, absent := range tc.expectedAbsent {
				assert.NotContains(t, rec.Body.String(), absent, "el cuerpo filtra la causa interna")
			}
		})
	}
}

// Caso AH-01g · el request decodificado llega al servicio
func TestValidateAccessGrant_AH01g(t *testing.T) {
	testCases := []struct {
		name              string
		body              string
		expectedMethod    string
		expectedVisitorID string
	}{
		{
			name:              "should hand the decoded request to the service when the body is valid",
			body:              `{"method":"PRE_AUTH","visitor_id_number":"77"}`,
			expectedMethod:    MethodPreAuth,
			expectedVisitorID: "77",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			var got ValidateAccessRequest
			s.validateAccess = func(_ context.Context, r ValidateAccessRequest) (*ValidateAccessResponse, error) {
				got = r
				return &ValidateAccessResponse{Valid: false, Reason: ReasonNotFound}, nil
			}

			rec := do(NewHandler(s).ValidateAccessGrant, "POST", "/validate", tc.body, context.Background(), nil)

			assert.Equal(t, 200, rec.Code)
			assert.Equal(t, tc.expectedMethod, got.Method)
			require.NotNil(t, got.VisitorIDNumber)
			assert.Equal(t, tc.expectedVisitorID, *got.VisitorIDNumber)
		})
	}
}

// Caso AH-02 · 503 por QR caído (a–g)
// Técnica: Valores límite.
// Entrada: RetryAfter 1,5 s/1 s/1 ms/0/sin UnavailableError/envuelto 3 s; ruta de escritura
// Debe hacer / esperado: Retry-After 2/1/1/10/10/3; code QR_001; fallback: PRE_AUTH; causa
func TestValidateAccessGrant_AH02(t *testing.T) {
	testCases := []struct {
		name          string
		err           error
		expectedRetry string
		expectedCause string
	}{
		{
			name:          "AH-02a should send Retry-After 2 when 1.5s are left",
			err:           &qrsystem.UnavailableError{Cause: qrsystem.CauseCircuitOpen, RetryAfter: 1500 * time.Millisecond},
			expectedRetry: "2",
			expectedCause: qrsystem.CauseCircuitOpen,
		},
		{
			name:          "AH-02b should send Retry-After 1 when 1s is left",
			err:           &qrsystem.UnavailableError{Cause: qrsystem.CauseTimeout, RetryAfter: time.Second},
			expectedRetry: "1",
			expectedCause: qrsystem.CauseTimeout,
		},
		{
			name:          "AH-02c should send Retry-After 1 when 1ms is left",
			err:           &qrsystem.UnavailableError{Cause: qrsystem.CauseOverloaded, RetryAfter: time.Millisecond},
			expectedRetry: "1",
			expectedCause: qrsystem.CauseOverloaded,
		},
		{
			name:          "AH-02d should default Retry-After to 10 when RetryAfter is zero",
			err:           &qrsystem.UnavailableError{Cause: qrsystem.CauseError},
			expectedRetry: "10",
			expectedCause: qrsystem.CauseError,
		},
		{
			name:          "AH-02e should default to 10 and cause ERROR when the error is a bare ErrUnavailable",
			err:           qrsystem.ErrUnavailable,
			expectedRetry: "10",
			expectedCause: qrsystem.CauseError,
		},
		{
			name:          "AH-02f should unwrap the UnavailableError when it is wrapped with %w",
			err:           fmt.Errorf("issue: %w", &qrsystem.UnavailableError{Cause: qrsystem.CauseTimeout, RetryAfter: 3 * time.Second}),
			expectedRetry: "3",
			expectedCause: qrsystem.CauseTimeout,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			s.validateAccess = func(context.Context, ValidateAccessRequest) (*ValidateAccessResponse, error) { return nil, tc.err }

			rec := do(NewHandler(s).ValidateAccessGrant, "POST", "/validate", `{"method":"QR"}`, context.Background(), nil)

			assertStatus(t, rec, 503, apperr.ErrCodeQRUnavailable)
			assert.Equal(t, tc.expectedRetry, rec.Header().Get("Retry-After"))
			d := errBody(t, rec).Error.Details
			assert.Equal(t, "PRE_AUTH", d["fallback"])
			assert.Equal(t, tc.expectedCause, d["cause"])
			assert.Equal(t, tc.expectedRetry, fmt.Sprint(d["retry_after_seconds"]))
		})
	}

	writeCases := []struct {
		name string
		down error
	}{
		{
			name: "AH-02g should return 503 QR_001 on the write routes when the QR system is down",
			down: &qrsystem.UnavailableError{Cause: qrsystem.CauseCircuitOpen, RetryAfter: time.Second},
		},
	}
	for _, tc := range writeCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			s.createQRCode = func(context.Context, uuid.UUID, uuid.UUID, CreateQRCodeRequest) (*AccessGrantResponse, error) {
				return nil, tc.down
			}

			rec := do(NewHandler(s).CreateQRCode, "POST", "/qr", validQRBody(), ctxWith(uuid.New(), uuid.New()), nil)

			assertStatus(t, rec, 503, apperr.ErrCodeQRUnavailable)
		})
	}
}

// Caso AH-04 · respondGrantWriteError
// Técnica: Tabla de decisión.
// Entrada: Denied, Denied envuelto, UnitNotFound, Mismatch, error con "pq:"
// Debe hacer / esperado: 403; 403; 404; 422 (unit_id); 500 sin "pq:" ni nombres de constraint
func TestRespondGrantWriteError(t *testing.T) {
	testCases := []struct {
		name           string
		err            error
		expectedStatus int
		expectedCode   apperr.ErrorCode
		expectedAbsent []string
	}{
		{
			name:           "AH-04a should return 403 when the access is denied",
			err:            ErrUnitAccessDenied,
			expectedStatus: 403,
			expectedCode:   apperr.ErrCodePermissionDenied,
		},
		{
			name:           "AH-04b should return 403 when the denial is wrapped",
			err:            fmt.Errorf("x: %w", ErrUnitAccessDenied),
			expectedStatus: 403,
			expectedCode:   apperr.ErrCodePermissionDenied,
		},
		{
			name:           "AH-04c should return 404 when the unit does not exist",
			err:            ErrUnitNotFound,
			expectedStatus: 404,
			expectedCode:   apperr.ErrCodeResourceNotFound,
		},
		{
			name:           "AH-04d should return 422 on unit_id when the unit belongs to another complex",
			err:            ErrUnitComplexMismatch,
			expectedStatus: 422,
			expectedCode:   apperr.ErrCodeValidationFailed,
		},
		{
			name:           "AH-04e should return 500 without leaking the cause when the error is unknown",
			err:            errors.New("pq: duplicate key value violates constraint access_grants_pkey"),
			expectedStatus: 500,
			expectedCode:   apperr.ErrCodeInternalError,
			expectedAbsent: []string{"pq:", "access_grants_pkey"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			respondGrantWriteError(rec, tc.err)

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
			for _, absent := range tc.expectedAbsent {
				assert.NotContains(t, rec.Body.String(), absent, "el cuerpo filtra la causa")
			}
			if tc.expectedStatus == 422 {
				assert.Len(t, fieldErrs(t, rec, "unit_id"), 1)
			}
		})
	}
}

// Caso AH-05 · GetAccessGrant
// Técnica: Partición en clases de equivalencia.
// Entrada: id no UUID; Denied; NotFound; otro; feliz; sin complejo/usuario
// Debe hacer / esperado: 400 sin servicio; 404 con cuerpo idéntico para Denied y NotFound; 500;
// 200 con args correctos; 422 / 401
func TestGetAccessGrant_AH05(t *testing.T) {
	user, cx, id := uuid.New(), uuid.New(), uuid.New()
	idParams := map[string]string{"id": id.String()}
	testCases := []struct {
		name            string
		ctx             context.Context
		params          map[string]string
		serviceErr      error
		expectedStatus  int
		expectedCode    apperr.ErrorCode
		expectedService int
	}{
		{
			name:           "AH-05a should return 400 without calling the service when the id is not a uuid",
			ctx:            ctxWith(user, cx),
			params:         map[string]string{"id": "abc"},
			expectedStatus: 400,
			expectedCode:   apperr.ErrCodeBadRequest,
		},
		{
			name:            "AH-05b1 should return 404 when the access is denied (anti-enumeration)",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			serviceErr:      ErrUnitAccessDenied,
			expectedStatus:  404,
			expectedService: 1,
		},
		{
			name:            "AH-05b2 should return 404 when the grant does not exist",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			serviceErr:      ErrAccessGrantNotFound,
			expectedStatus:  404,
			expectedService: 1,
		},
		{
			name:            "AH-05b3 should return 500 when the service fails",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			serviceErr:      errors.New("db down"),
			expectedStatus:  500,
			expectedService: 1,
		},
		{
			name:           "AH-05e1 should return 422 without calling the service when the complex is missing",
			ctx:            ctxWith(user, uuid.Nil),
			params:         idParams,
			expectedStatus: 422,
			expectedCode:   apperr.ErrCodeValidationFailed,
		},
		{
			name:           "AH-05e2 should return 401 without calling the service when the user is missing",
			ctx:            ctxWith(uuid.Nil, cx),
			params:         idParams,
			expectedStatus: 401,
			expectedCode:   apperr.ErrCodeAuthFailed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			if tc.expectedService > 0 {
				s.getAccessGrant = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*AccessGrant, error) {
					return nil, tc.serviceErr
				}
			}

			rec := do(NewHandler(s).GetAccessGrant, "GET", "/x", "", tc.ctx, tc.params)

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
			assert.Equal(t, tc.expectedService, s.total())
			if tc.expectedStatus == 404 {
				d := errBody(t, rec).Error.Details
				assert.Equal(t, "AccessGrant", d["resource"])
				assert.Equal(t, id.String(), d["id"])
			}
		})
	}

	t.Run("AH-05c should answer 403 and 404 with identical bodies when the grant is denied or missing", func(t *testing.T) {
		bodyFor := func(err error) []byte {
			s := newStub(t)
			s.getAccessGrant = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*AccessGrant, error) { return nil, err }
			return do(NewHandler(s).GetAccessGrant, "GET", "/x", "", ctxWith(user, cx), idParams).Body.Bytes()
		}

		denied, missing := bodyFor(ErrUnitAccessDenied), bodyFor(ErrAccessGrantNotFound)

		assert.True(t, bytes.Equal(denied, missing), "los cuerpos deben ser identicos: %q vs %q", denied, missing)
	})

	t.Run("AH-05d should return 200 and pass complex, user and id to the service when the request is valid", func(t *testing.T) {
		s := newStub(t)
		s.getAccessGrant = func(_ context.Context, c, u, i uuid.UUID) (*AccessGrant, error) {
			assert.Equal(t, cx, c)
			assert.Equal(t, user, u)
			assert.Equal(t, id, i)
			return &AccessGrant{ID: id, Status: StatusActive}, nil
		}

		rec := do(NewHandler(s).GetAccessGrant, "GET", "/x", "", ctxWith(user, cx), idParams)

		require.Equal(t, 200, rec.Code, rec.Body.String())
		var out struct{ Data AccessGrant }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		assert.Equal(t, id, out.Data.ID)
	})
}

// Caso AH-06 · CancelAccessGrant (a, b, d, e)
// Técnica: Partición en clases de equivalencia.
// Entrada: igual
// Debe hacer / esperado: 400; 404/404/500; 200 con mensaje; 422/401
func TestCancelAccessGrant_AH06(t *testing.T) {
	user, cx, id := uuid.New(), uuid.New(), uuid.New()
	idParams := map[string]string{"id": id.String()}
	testCases := []struct {
		name            string
		ctx             context.Context
		params          map[string]string
		serviceErr      error
		expectedStatus  int
		expectedCode    apperr.ErrorCode
		expectedService int
		expectedBody    string
	}{
		{
			name:           "AH-06a should return 400 without calling the service when the id is not a uuid",
			ctx:            ctxWith(user, cx),
			params:         map[string]string{"id": "x"},
			expectedStatus: 400,
			expectedCode:   apperr.ErrCodeBadRequest,
		},
		{
			name:            "AH-06b1 should return 404 when the access is denied",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			serviceErr:      ErrUnitAccessDenied,
			expectedStatus:  404,
			expectedService: 1,
		},
		{
			name:            "AH-06b2 should return 404 when the grant does not exist",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			serviceErr:      ErrAccessGrantNotFound,
			expectedStatus:  404,
			expectedService: 1,
		},
		{
			name:            "AH-06b3 should return 500 when the service fails",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			serviceErr:      errors.New("db down"),
			expectedStatus:  500,
			expectedService: 1,
		},
		{
			name:            "AH-06d should return 200 with a message when the grant is cancelled",
			ctx:             ctxWith(user, cx),
			params:          idParams,
			expectedStatus:  200,
			expectedService: 1,
			expectedBody:    "Access grant cancelled successfully",
		},
		{
			name:           "AH-06e1 should return 422 without calling the service when the complex is missing",
			ctx:            ctxWith(user, uuid.Nil),
			params:         idParams,
			expectedStatus: 422,
			expectedCode:   apperr.ErrCodeValidationFailed,
		},
		{
			name:           "AH-06e2 should return 401 without calling the service when the user is missing",
			ctx:            ctxWith(uuid.Nil, cx),
			params:         idParams,
			expectedStatus: 401,
			expectedCode:   apperr.ErrCodeAuthFailed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			if tc.expectedService > 0 {
				s.cancelAccessGrant = func(_ context.Context, c, u, i uuid.UUID) error {
					assert.Equal(t, cx, c)
					assert.Equal(t, user, u)
					assert.Equal(t, id, i)
					return tc.serviceErr
				}
			}

			rec := do(NewHandler(s).CancelAccessGrant, "PATCH", "/x", "", tc.ctx, tc.params)

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
			assert.Equal(t, tc.expectedService, s.total())
			if tc.expectedBody != "" {
				assert.Contains(t, rec.Body.String(), tc.expectedBody)
			}
		})
	}
}

// Caso AH-07 · precondiciones de las 4 escrituras (a–h)
// Técnica: Tabla de decisión.
// Entrada: sin complejo; sin usuario; JSON malformado; request inválido; cuerpo >1 MiB; lecturas;
// errores del servicio
// Debe hacer / esperado: 422; 401; 400; 422 con campos y servicio 0 llamadas; 413; traducción de
// errores
func TestWriteHandlers_AH07(t *testing.T) {
	user, cx := uuid.New(), uuid.New()
	writes := map[string]func(h *Handler) http.HandlerFunc{
		"CreateQRCode":      func(h *Handler) http.HandlerFunc { return h.CreateQRCode },
		"CreateQRBatch":     func(h *Handler) http.HandlerFunc { return h.CreateQRBatch },
		"CreatePreAuth":     func(h *Handler) http.HandlerFunc { return h.CreatePreAuth },
		"CreateAccessGrant": func(h *Handler) http.HandlerFunc { return h.CreateAccessGrant },
	}
	invalid := `{"unit_id":"` + uuid.NewString() + `"}` // sin valid_until -> falla validate()
	big := `{"visitor_name":"` + strings.Repeat("x", int(apperr.MaxRequestBodyBytes)+10) + `"}`
	type preconditionCase struct {
		name           string
		ctx            context.Context
		body           string
		expectedStatus int
		expectedCode   apperr.ErrorCode
		expectDetails  bool
	}
	preconditions := []preconditionCase{
		{
			name:           "AH-07a should return 422 when the complex is missing",
			ctx:            ctxWith(user, uuid.Nil),
			body:           validQRBody(),
			expectedStatus: 422,
			expectedCode:   apperr.ErrCodeValidationFailed,
		},
		{
			name:           "AH-07b should return 401 when the user is missing",
			ctx:            ctxWith(uuid.Nil, cx),
			body:           validQRBody(),
			expectedStatus: 401,
			expectedCode:   apperr.ErrCodeAuthFailed,
		},
		{
			name:           "AH-07c should return 400 when the json is malformed",
			ctx:            ctxWith(user, cx),
			body:           `{"unit_id":`,
			expectedStatus: 400,
			expectedCode:   apperr.ErrCodeBadRequest,
		},
		{
			name:           "AH-07d should return 422 with the invalid fields when the request is invalid",
			ctx:            ctxWith(user, cx),
			body:           invalid,
			expectedStatus: 422,
			expectedCode:   apperr.ErrCodeValidationFailed,
			expectDetails:  true,
		},
		{
			name:           "AH-07e should return 413 when the body exceeds the limit",
			ctx:            ctxWith(user, cx),
			body:           big,
			expectedStatus: 413,
			expectedCode:   apperr.ErrCodePayloadTooLarge,
		},
	}

	for _, pc := range preconditions {
		for name, pick := range writes {
			t.Run(pc.name+" ("+name+")", func(t *testing.T) {
				s := newStub(t)

				rec := do(pick(NewHandler(s)), "POST", "/x", pc.body, pc.ctx, nil)

				assertStatus(t, rec, pc.expectedStatus, pc.expectedCode)
				assert.Zero(t, s.total(), "el servicio no debe llamarse")
				if pc.expectDetails {
					details := len(fieldErrs(t, rec, "valid_until")) + len(fieldErrs(t, rec, "quantity")) + len(fieldErrs(t, rec, "visitor_name"))
					assert.Positive(t, details, "debe detallar los campos invalidos: %s", rec.Body)
				}
			})
		}
	}

	reads := map[string]func(h *Handler) http.HandlerFunc{
		"GetQRCodes":           func(h *Handler) http.HandlerFunc { return h.GetQRCodes },
		"GetPreAuthorizations": func(h *Handler) http.HandlerFunc { return h.GetPreAuthorizations },
		"GetGrantSummary":      func(h *Handler) http.HandlerFunc { return h.GetGrantSummary },
	}
	readCases := []struct {
		name           string
		ctx            context.Context
		expectedStatus int
		expectedCode   apperr.ErrorCode
	}{
		{
			name:           "AH-07f should return 422 when a read has no complex",
			ctx:            ctxWith(user, uuid.Nil),
			expectedStatus: 422,
			expectedCode:   apperr.ErrCodeValidationFailed,
		},
		{
			name:           "AH-07f should return 401 when a read has no user",
			ctx:            ctxWith(uuid.Nil, cx),
			expectedStatus: 401,
			expectedCode:   apperr.ErrCodeAuthFailed,
		},
	}
	for _, rc := range readCases {
		for name, pick := range reads {
			if name == "GetGrantSummary" && rc.expectedStatus == 401 {
				continue // el resumen solo exige complejo
			}
			t.Run(rc.name+" ("+name+")", func(t *testing.T) {
				s := newStub(t)

				rec := do(pick(NewHandler(s)), "GET", "/x", "", rc.ctx, nil)

				assertStatus(t, rec, rc.expectedStatus, rc.expectedCode)
				assert.Zero(t, s.total(), "el servicio no debe llamarse")
			})
		}
	}

	until := time.Now().Add(time.Hour).Format(time.RFC3339)
	now := time.Now().Format(time.RFC3339)
	translationCases := []struct {
		name           string
		handler        func(h *Handler) http.HandlerFunc
		body           string
		configure      func(s *stubService)
		expectedStatus int
		expectedCode   apperr.ErrorCode
	}{
		{
			name:    "AH-07h should return 404 when CreatePreAuth fails with ErrUnitNotFound",
			handler: func(h *Handler) http.HandlerFunc { return h.CreatePreAuth },
			body:    fmt.Sprintf(`{"unit_id":%q,"visitor_name":"L","visitor_id_number":"1","visitor_type":"GUEST","valid_from":%q,"valid_until":%q}`, uuid.New(), now, until),
			configure: func(s *stubService) {
				s.createPreAuth = func(context.Context, uuid.UUID, uuid.UUID, CreatePreAuthRequest) (*AccessGrant, error) {
					return nil, ErrUnitNotFound
				}
			},
			expectedStatus: 404, expectedCode: apperr.ErrCodeResourceNotFound,
		},
		{
			name:    "AH-07h should return 422 when CreateAccessGrant fails with ErrUnitComplexMismatch",
			handler: func(h *Handler) http.HandlerFunc { return h.CreateAccessGrant },
			body:    fmt.Sprintf(`{"unit_id":%q,"method":"QR","visitor_type":"GUEST","visitor_name":"L","valid_until":%q}`, uuid.New(), until),
			configure: func(s *stubService) {
				s.createAccessGrant = func(context.Context, uuid.UUID, uuid.UUID, CreateAccessGrantRequest) (*AccessGrant, error) {
					return nil, ErrUnitComplexMismatch
				}
			},
			expectedStatus: 422, expectedCode: apperr.ErrCodeValidationFailed,
		},
		{
			name:    "AH-07g should return 403 when CreateQRBatch fails with ErrUnitAccessDenied",
			handler: func(h *Handler) http.HandlerFunc { return h.CreateQRBatch },
			body:    fmt.Sprintf(`{"unit_id":%q,"quantity":3,"valid_from":%q,"valid_until":%q}`, uuid.New(), now, until),
			configure: func(s *stubService) {
				s.createQRBatch = func(context.Context, uuid.UUID, uuid.UUID, CreateQRBatchRequest) ([]*AccessGrant, error) {
					return nil, ErrUnitAccessDenied
				}
			},
			expectedStatus: 403, expectedCode: apperr.ErrCodePermissionDenied,
		},
	}
	for _, tc := range translationCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			tc.configure(s)

			rec := do(tc.handler(NewHandler(s)), "POST", "/x", tc.body, ctxWith(user, cx), nil)

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
		})
	}
}

// Caso AH-08 · GetUnitAccessGrants (chi.RouteContext)
// Técnica: Partición en clases de equivalencia.
// Entrada: unitId inválido; con/sin status; error
// Debe hacer / esperado: 400; puntero/nil; 500
func TestGetUnitAccessGrants_AH08(t *testing.T) {
	unit := uuid.New()
	testCases := []struct {
		name            string
		unitParam       string
		target          string
		serviceErr      error
		expectedStatus  int
		expectedCode    apperr.ErrorCode
		expectedStatusQ *string
		expectedService int
	}{
		{
			name:           "AH-08a should return 400 without calling the service when unitId is invalid",
			unitParam:      "no-uuid",
			target:         "/x",
			expectedStatus: 400,
			expectedCode:   apperr.ErrCodeBadRequest,
		},
		{
			name:            "AH-08b should pass a nil status to the service when no status is given",
			unitParam:       unit.String(),
			target:          "/x",
			expectedStatus:  200,
			expectedService: 1,
		},
		{
			name:            "AH-08b should pass a status pointer to the service when status is given",
			unitParam:       unit.String(),
			target:          "/x?status=ACTIVE",
			expectedStatus:  200,
			expectedStatusQ: testutil.Ptr("ACTIVE"),
			expectedService: 1,
		},
		{
			name:            "AH-08c should return 500 when the service fails",
			unitParam:       unit.String(),
			target:          "/x",
			serviceErr:      errors.New("db"),
			expectedStatus:  500,
			expectedCode:    apperr.ErrCodeInternalError,
			expectedService: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			var gotStatus *string
			if tc.expectedService > 0 {
				s.unitGrants = func(_ context.Context, id uuid.UUID, st *string) ([]*AccessGrant, error) {
					assert.Equal(t, unit, id)
					gotStatus = st
					if tc.serviceErr != nil {
						return nil, tc.serviceErr
					}
					return []*AccessGrant{{ID: uuid.New()}}, nil
				}
			}

			rec := do(NewHandler(s).GetUnitAccessGrants, "GET", tc.target, "", context.Background(), map[string]string{"unitId": tc.unitParam})

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
			assert.Equal(t, tc.expectedService, s.total())
			assert.Equal(t, tc.expectedStatusQ, gotStatus)
		})
	}
}

// Caso AH-09 · casos felices (a–i)
// Técnica: Partición en clases de equivalencia.
// Entrada: las 4 creaciones, validate, listados, summary, qr-system
// Debe hacer / esperado: 201 / 200 con el cuerpo del stub; validate de negocio denegado = 200;
// listados con error = 500
func TestHandler_AH09(t *testing.T) {
	user, cx := uuid.New(), uuid.New()
	ctx := ctxWith(user, cx)
	id := uuid.New()
	grant := &AccessGrant{ID: id, Status: StatusActive}
	list := func(context.Context, uuid.UUID, uuid.UUID) ([]*AccessGrant, error) { return []*AccessGrant{grant}, nil }
	failing := func(context.Context, uuid.UUID, uuid.UUID) ([]*AccessGrant, error) { return nil, errors.New("db") }
	now, until := time.Now().Format(time.RFC3339), time.Now().Add(time.Hour).Format(time.RFC3339)

	testCases := []struct {
		name           string
		handler        func(h *Handler) http.HandlerFunc
		method         string
		body           string
		configure      func(t *testing.T, s *stubService)
		expectedStatus int
		expectedCode   apperr.ErrorCode
		expectedBody   []string
	}{
		{
			name:    "AH-09a should return 201 with the grant when CreateQRCode works",
			handler: func(h *Handler) http.HandlerFunc { return h.CreateQRCode }, method: "POST", body: validQRBody(),
			configure: func(t *testing.T, s *stubService) {
				s.createQRCode = func(_ context.Context, c, u uuid.UUID, r CreateQRCodeRequest) (*AccessGrantResponse, error) {
					assert.Equal(t, cx, c)
					assert.Equal(t, user, u)
					assert.NotEqual(t, uuid.Nil, r.UnitID)
					return &AccessGrantResponse{AccessGrant: *grant, UnitName: "A-101"}, nil
				}
			},
			expectedStatus: 201, expectedBody: []string{id.String(), `"success":true`},
		},
		{
			name:    "AH-09b should return 201 with the grants when CreateQRBatch works",
			handler: func(h *Handler) http.HandlerFunc { return h.CreateQRBatch }, method: "POST",
			body: fmt.Sprintf(`{"unit_id":%q,"quantity":5,"valid_from":%q,"valid_until":%q}`, uuid.New(), now, until),
			configure: func(t *testing.T, s *stubService) {
				s.createQRBatch = func(_ context.Context, _, _ uuid.UUID, r CreateQRBatchRequest) ([]*AccessGrant, error) {
					assert.Equal(t, 5, r.Quantity)
					return []*AccessGrant{grant}, nil
				}
			},
			expectedStatus: 201, expectedBody: []string{id.String(), `"success":true`},
		},
		{
			name:    "AH-09c should return 201 with the grant when CreatePreAuth works",
			handler: func(h *Handler) http.HandlerFunc { return h.CreatePreAuth }, method: "POST",
			body: fmt.Sprintf(`{"unit_id":%q,"visitor_name":"Luis","visitor_id_number":"1","visitor_type":"GUEST","valid_from":%q,"valid_until":%q}`, uuid.New(), now, until),
			configure: func(t *testing.T, s *stubService) {
				s.createPreAuth = func(context.Context, uuid.UUID, uuid.UUID, CreatePreAuthRequest) (*AccessGrant, error) {
					return grant, nil
				}
			},
			expectedStatus: 201, expectedBody: []string{id.String(), `"success":true`},
		},
		{
			name:    "AH-09d should return 201 with the grant when CreateAccessGrant works",
			handler: func(h *Handler) http.HandlerFunc { return h.CreateAccessGrant }, method: "POST",
			body: fmt.Sprintf(`{"unit_id":%q,"method":"QR","visitor_type":"GUEST","visitor_name":"Luis","valid_until":%q}`, uuid.New(), until),
			configure: func(t *testing.T, s *stubService) {
				s.createAccessGrant = func(context.Context, uuid.UUID, uuid.UUID, CreateAccessGrantRequest) (*AccessGrant, error) {
					return grant, nil
				}
			},
			expectedStatus: 201, expectedBody: []string{id.String(), `"success":true`},
		},
		{
			name:    "AH-09e should return 200 with the service body when the access is valid",
			handler: func(h *Handler) http.HandlerFunc { return h.ValidateAccessGrant }, method: "POST", body: `{"method":"QR","qr_code":"abc"}`,
			configure: func(t *testing.T, s *stubService) {
				s.validateAccess = func(context.Context, ValidateAccessRequest) (*ValidateAccessResponse, error) {
					return &ValidateAccessResponse{Valid: true, Message: "Access granted", AccessGrant: grant}, nil
				}
			},
			expectedStatus: 200, expectedBody: []string{id.String(), `"valid":true`, "Access granted"},
		},
		{
			name:    "AH-09f should still return 200 when the business validation denies the access",
			handler: func(h *Handler) http.HandlerFunc { return h.ValidateAccessGrant }, method: "POST", body: `{"method":"QR","qr_code":"abc"}`,
			configure: func(t *testing.T, s *stubService) {
				s.validateAccess = func(context.Context, ValidateAccessRequest) (*ValidateAccessResponse, error) {
					return &ValidateAccessResponse{Valid: false, Reason: ReasonExpired}, nil
				}
			},
			expectedStatus: 200, expectedBody: []string{ReasonExpired},
		},
		{
			name:    "AH-09g should return 200 when GetQRCodes lists the grants",
			handler: func(h *Handler) http.HandlerFunc { return h.GetQRCodes }, method: "GET",
			configure:      func(t *testing.T, s *stubService) { s.getQRCodes = list },
			expectedStatus: 200, expectedBody: []string{id.String(), `"success":true`},
		},
		{
			name:    "AH-09g should return 200 when GetPreAuthorizations lists the grants",
			handler: func(h *Handler) http.HandlerFunc { return h.GetPreAuthorizations }, method: "GET",
			configure:      func(t *testing.T, s *stubService) { s.getPreAuths = list },
			expectedStatus: 200, expectedBody: []string{id.String(), `"success":true`},
		},
		{
			name:    "AH-09g should return 200 with the totals when GetGrantSummary works",
			handler: func(h *Handler) http.HandlerFunc { return h.GetGrantSummary }, method: "GET",
			configure: func(t *testing.T, s *stubService) {
				s.grantSummary = func(_ context.Context, c uuid.UUID) (*GrantSummary, error) {
					assert.Equal(t, cx, c)
					return &GrantSummary{Total: 3, Active: 2}, nil
				}
			},
			expectedStatus: 200, expectedBody: []string{`"total":3`},
		},
		{
			name:    "AH-09h should return 500 when GetQRCodes fails",
			handler: func(h *Handler) http.HandlerFunc { return h.GetQRCodes }, method: "GET",
			configure:      func(t *testing.T, s *stubService) { s.getQRCodes = failing },
			expectedStatus: 500, expectedCode: apperr.ErrCodeInternalError,
		},
		{
			name:    "AH-09h should return 500 when GetPreAuthorizations fails",
			handler: func(h *Handler) http.HandlerFunc { return h.GetPreAuthorizations }, method: "GET",
			configure:      func(t *testing.T, s *stubService) { s.getPreAuths = failing },
			expectedStatus: 500, expectedCode: apperr.ErrCodeInternalError,
		},
		{
			name:    "AH-09h should return 500 when GetGrantSummary fails",
			handler: func(h *Handler) http.HandlerFunc { return h.GetGrantSummary }, method: "GET",
			configure: func(t *testing.T, s *stubService) {
				s.grantSummary = func(context.Context, uuid.UUID) (*GrantSummary, error) { return nil, errors.New("db") }
			},
			expectedStatus: 500, expectedCode: apperr.ErrCodeInternalError,
		},
		{
			name:    "AH-09i should return 200 with the state when QRSystemStatus is requested",
			handler: func(h *Handler) http.HandlerFunc { return h.QRSystemStatus }, method: "GET",
			configure: func(t *testing.T, s *stubService) {
				s.qrStatus = func() qrsystem.Public {
					return qrsystem.Public{Available: false, State: "OPEN", RetryAfterSeconds: 4, Fallback: "PRE_AUTH"}
				}
			},
			expectedStatus: 200, expectedBody: []string{`"state":"OPEN"`, `"fallback":"PRE_AUTH"`},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStub(t)
			tc.configure(t, s)

			rec := do(tc.handler(NewHandler(s)), tc.method, "/x", tc.body, ctx, nil)

			assertStatus(t, rec, tc.expectedStatus, tc.expectedCode)
			for _, want := range tc.expectedBody {
				assert.Contains(t, rec.Body.String(), want)
			}
		})
	}
}

// ── dobles y utilidades ─────────────────────────────────────────────────────

// stubService: STUB + SPY de Service. Un método sin función configurada hace
// fallar la prueba (no se esperaba esa llamada).
type stubService struct {
	t     *testing.T
	calls map[string]int

	createQRCode      func(ctx context.Context, complexID, createdBy uuid.UUID, req CreateQRCodeRequest) (*AccessGrantResponse, error)
	createQRBatch     func(ctx context.Context, complexID, createdBy uuid.UUID, req CreateQRBatchRequest) ([]*AccessGrant, error)
	getQRCodes        func(ctx context.Context, complexID, userID uuid.UUID) ([]*AccessGrant, error)
	grantSummary      func(ctx context.Context, complexID uuid.UUID) (*GrantSummary, error)
	createPreAuth     func(ctx context.Context, complexID, createdBy uuid.UUID, req CreatePreAuthRequest) (*AccessGrant, error)
	getPreAuths       func(ctx context.Context, complexID, userID uuid.UUID) ([]*AccessGrant, error)
	createAccessGrant func(ctx context.Context, complexID, createdBy uuid.UUID, req CreateAccessGrantRequest) (*AccessGrant, error)
	getAccessGrant    func(ctx context.Context, complexID, userID, id uuid.UUID) (*AccessGrant, error)
	cancelAccessGrant func(ctx context.Context, complexID, userID, id uuid.UUID) error
	validateAccess    func(ctx context.Context, req ValidateAccessRequest) (*ValidateAccessResponse, error)
	unitGrants        func(ctx context.Context, unitID uuid.UUID, status *string) ([]*AccessGrant, error)
	qrStatus          func() qrsystem.Public
}

func newStub(t *testing.T) *stubService { return &stubService{t: t, calls: map[string]int{}} }

func (s *stubService) hit(name string, configured bool) {
	s.t.Helper()
	s.calls[name]++
	if !configured {
		require.FailNowf(s.t, "llamada inesperada al servicio", "%s", name)
	}
}
func (s *stubService) total() int {
	n := 0
	for _, c := range s.calls {
		n += c
	}
	return n
}
func (s *stubService) CreateQRCode(ctx context.Context, c, u uuid.UUID, r CreateQRCodeRequest) (*AccessGrantResponse, error) {
	s.hit("CreateQRCode", s.createQRCode != nil)
	return s.createQRCode(ctx, c, u, r)
}
func (s *stubService) CreateQRBatch(ctx context.Context, c, u uuid.UUID, r CreateQRBatchRequest) ([]*AccessGrant, error) {
	s.hit("CreateQRBatch", s.createQRBatch != nil)
	return s.createQRBatch(ctx, c, u, r)
}
func (s *stubService) GetQRCodes(ctx context.Context, c, u uuid.UUID) ([]*AccessGrant, error) {
	s.hit("GetQRCodes", s.getQRCodes != nil)
	return s.getQRCodes(ctx, c, u)
}
func (s *stubService) GrantSummary(ctx context.Context, c uuid.UUID) (*GrantSummary, error) {
	s.hit("GrantSummary", s.grantSummary != nil)
	return s.grantSummary(ctx, c)
}
func (s *stubService) CreatePreAuth(ctx context.Context, c, u uuid.UUID, r CreatePreAuthRequest) (*AccessGrant, error) {
	s.hit("CreatePreAuth", s.createPreAuth != nil)
	return s.createPreAuth(ctx, c, u, r)
}
func (s *stubService) GetPreAuthorizations(ctx context.Context, c, u uuid.UUID) ([]*AccessGrant, error) {
	s.hit("GetPreAuthorizations", s.getPreAuths != nil)
	return s.getPreAuths(ctx, c, u)
}
func (s *stubService) CreateAccessGrant(ctx context.Context, c, u uuid.UUID, r CreateAccessGrantRequest) (*AccessGrant, error) {
	s.hit("CreateAccessGrant", s.createAccessGrant != nil)
	return s.createAccessGrant(ctx, c, u, r)
}
func (s *stubService) GetAccessGrant(ctx context.Context, c, u, id uuid.UUID) (*AccessGrant, error) {
	s.hit("GetAccessGrant", s.getAccessGrant != nil)
	return s.getAccessGrant(ctx, c, u, id)
}
func (s *stubService) CancelAccessGrant(ctx context.Context, c, u, id uuid.UUID) error {
	s.hit("CancelAccessGrant", s.cancelAccessGrant != nil)
	return s.cancelAccessGrant(ctx, c, u, id)
}
func (s *stubService) ValidateAccess(ctx context.Context, r ValidateAccessRequest) (*ValidateAccessResponse, error) {
	s.hit("ValidateAccess", s.validateAccess != nil)
	return s.validateAccess(ctx, r)
}
func (s *stubService) GetUnitAccessGrants(ctx context.Context, id uuid.UUID, st *string) ([]*AccessGrant, error) {
	s.hit("GetUnitAccessGrants", s.unitGrants != nil)
	return s.unitGrants(ctx, id, st)
}
func (s *stubService) QRSystemStatus() qrsystem.Public {
	s.hit("QRSystemStatus", s.qrStatus != nil)
	return s.qrStatus()
}

// do ejecuta un handler con el contexto dado y parámetros de ruta chi opcionales.
func do(h http.HandlerFunc, method, target, body string, ctx context.Context, params map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if len(params) > 0 {
		rc := chi.NewRouteContext()
		for k, v := range params {
			rc.URLParams.Add(k, v)
		}
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rc)
	}
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(ctx))
	return rec
}

func errBody(t *testing.T, rec *httptest.ResponseRecorder) apperr.ErrorResponse {
	t.Helper()
	var e apperr.ErrorResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &e), "cuerpo de error no es JSON: %s", rec.Body.String())
	return e
}

func fieldErrs(t *testing.T, rec *httptest.ResponseRecorder, field string) []string {
	t.Helper()
	raw, _ := errBody(t, rec).Error.Details["field_errors"].(map[string]any)
	var out []string
	if list, ok := raw[field].([]any); ok {
		for _, v := range list {
			out = append(out, fmt.Sprint(v))
		}
	}
	return out
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, status int, code apperr.ErrorCode) {
	t.Helper()
	require.Equal(t, status, rec.Code, "cuerpo=%s", rec.Body.String())
	if code != "" {
		assert.Equal(t, code, errBody(t, rec).Error.Code)
	}
}

func validQRBody() string {
	return fmt.Sprintf(`{"unit_id":%q,"valid_until":%q}`, uuid.New(), time.Now().Add(2*time.Hour).Format(time.RFC3339))
}
