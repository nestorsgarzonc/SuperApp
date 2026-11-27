package notifier

import (
	"bytes"
	"context"
	"controldeaccesos/internal/testdoubles/spy"
	"controldeaccesos/internal/testdoubles/stub"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── casos existentes, migrados a stub.Transport ──────────────────────────────

// Caso NT-E1..E4 · 4 existentes migrados de httptest.Server a stub.Transport
// Técnica: Partición en clases de equivalencia, Transición de estados.
// Debe hacer / esperado: misma lógica y mismos oráculos
func TestNotify_NTE1(t *testing.T) {
	user := uuid.New()
	testCases := []struct {
		name           string
		base           string
		secret         string
		expectedSuffix string
	}{
		{
			name:           "should send the event to /internal/notifications with the secret when the base url has a trailing slash",
			base:           baseURL + "/",
			secret:         "s3cret",
			expectedSuffix: "/internal/notifications",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusAccepted})
			c, _ := newClient(tc.base, tc.secret, tr)

			c.Notify(context.Background(), Event{UserIDs: []uuid.UUID{user}, Category: CategoryVisitor, Title: "t", Body: "b"})
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, 1)
			got := decodeEvent(t, reqs[0])
			assert.True(t, strings.HasSuffix(reqs[0].URL, tc.expectedSuffix), reqs[0].URL)
			assert.Equal(t, tc.secret, reqs[0].Header.Get("X-Internal-Secret"))
			assert.Equal(t, Source, got.Source)
			assert.NotEmpty(t, got.EventID)
			assert.Equal(t, []uuid.UUID{user}, got.UserIDs)
		})
	}
}

// Caso NT-E1..E4 · 4 existentes migrados de httptest.Server a stub.Transport
// Técnica: Partición en clases de equivalencia, Transición de estados.
// Debe hacer / esperado: misma lógica y mismos oráculos
// Espera real: un backoff de 500 ms (R3 no aprobado: no se puede inyectar el sleep).
func TestNotify_NTE2(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name             string
		replies          []stub.Reply
		expectedAttempts int
	}{
		{
			name:             "should retry with the same event_id when the first attempt is a 5xx",
			replies:          []stub.Reply{{Status: http.StatusInternalServerError}, {Status: http.StatusAccepted}},
			expectedAttempts: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := stub.NewTransport(tc.replies...)
			c, _ := newClient(baseURL, "", tr)

			c.Notify(context.Background(), Event{UserIDs: []uuid.UUID{uuid.New()}, Category: CategoryAccess, Title: "t", Body: "b"})
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, tc.expectedAttempts)
			first, second := decodeEvent(t, reqs[0]).EventID, decodeEvent(t, reqs[1]).EventID
			assert.NotEmpty(t, first)
			assert.Equal(t, first, second, "el reintento no debe cambiar el event_id")
		})
	}
}

// Caso NT-E1..E4 · 4 existentes migrados de httptest.Server a stub.Transport
// Técnica: Partición en clases de equivalencia, Transición de estados.
// Debe hacer / esperado: misma lógica y mismos oráculos
func TestNotify_NTE3(t *testing.T) {
	testCases := []struct {
		name             string
		category         string
		status           int
		expectedAttempts int
	}{
		{
			name:             "should not retry when the service rejects the event with 422",
			category:         "NOPE",
			status:           http.StatusUnprocessableEntity,
			expectedAttempts: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: tc.status})
			c, _ := newClient(baseURL, "", tr)

			c.Notify(context.Background(), Event{UserIDs: []uuid.UUID{uuid.New()}, Category: tc.category, Title: "t", Body: "b"})
			_ = c.Close()

			assert.Len(t, tr.Requests(), tc.expectedAttempts)
		})
	}
}

// Caso NT-E1..E4 · 4 existentes migrados de httptest.Server a stub.Transport
// Técnica: Partición en clases de equivalencia, Transición de estados.
// Debe hacer / esperado: misma lógica y mismos oráculos
func TestNotify_NTE4(t *testing.T) {
	testCases := []struct {
		name  string
		base  string
		event Event
	}{
		{
			name:  "should not call the transport when the base url is empty",
			base:  "",
			event: Event{UserIDs: []uuid.UUID{uuid.New()}},
		},
		{
			name:  "should not call the transport when the event has no recipients",
			base:  baseURL,
			event: Event{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusOK})
			c, _ := newClient(tc.base, "", tr)

			c.Notify(context.Background(), tc.event)
			_ = c.Close()

			assert.Empty(t, tr.Requests())
		})
	}
}

// ── casos nuevos ─────────────────────────────────────────────────────────────

// Caso NT-01 · envío básico
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: POST a {base}/internal/notifications, Content-Type, secreto, source,
// event_id UUIDv7 (versión 7), resto del evento intacto
// source fijo, event_id UUIDv7, y el resto del evento intacto.
func TestNotify_NT01(t *testing.T) {
	complexID, user := uuid.New(), uuid.New()
	testCases := []struct {
		name  string
		event Event
	}{
		{
			name: "should POST a complete event with the secret and a UUIDv7 event_id when the event is valid",
			event: Event{
				ComplexID: &complexID, UserIDs: []uuid.UUID{user}, Category: CategoryAccess,
				Title: "Titulo", Body: "Cuerpo", Data: map[string]any{"grant_id": "g-1"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusAccepted})
			c, _ := newClient(baseURL, "s3cret", tr)

			c.Notify(context.Background(), tc.event)
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, 1)
			r := reqs[0]
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, baseURL+"/internal/notifications", r.URL)
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			assert.Equal(t, "s3cret", r.Header.Get("X-Internal-Secret"))
			got := decodeEvent(t, r)
			id, err := uuid.Parse(got.EventID)
			require.NoError(t, err)
			assert.EqualValues(t, 7, id.Version())
			assert.Equal(t, "control-de-accesos", got.Source)
			assert.Equal(t, CategoryAccess, got.Category)
			assert.Equal(t, "Titulo", got.Title)
			assert.Equal(t, "Cuerpo", got.Body)
			require.NotNil(t, got.ComplexID)
			assert.Equal(t, complexID, *got.ComplexID)
			assert.Equal(t, []uuid.UUID{user}, got.UserIDs)
			assert.Equal(t, "g-1", got.Data["grant_id"])
		})
	}
}

// Caso NT-02 · sin secreto
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: cabecera ausente
func TestNotify_NT02(t *testing.T) {
	testCases := []struct {
		name   string
		secret string
	}{
		{
			name:   "should not send the secret header when the secret is empty",
			secret: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusOK})
			c, _ := newClient(baseURL, tc.secret, tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, 1)
			assert.NotContains(t, reqs[0].Header, "X-Internal-Secret")
		})
	}
}

// Caso NT-03a-c · base con 0/1/3 "/" finales
// Técnica: Valores límite.
// Debe hacer / esperado: URL sin "//"
func TestNotify_NT03(t *testing.T) {
	testCases := []struct {
		name string
		base string
	}{
		{
			name: "NT-03a should build the url when the base has no trailing slash",
			base: baseURL,
		},
		{
			name: "NT-03b should build the url when the base has one trailing slash",
			base: baseURL + "/",
		},
		{
			name: "NT-03c should build the url when the base has several trailing slashes",
			base: baseURL + "///",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusOK})
			c, _ := newClient(tc.base, "", tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, 1)
			assert.Equal(t, baseURL+"/internal/notifications", reqs[0].URL)
		})
	}
}

// Caso NT-04a-c · sin URL / UserIDs nil / vacío
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: 0 llamadas, 0 avisos
func TestNotify_NT04(t *testing.T) {
	testCases := []struct {
		name  string
		base  string
		event Event
	}{
		{
			name:  "NT-04a should not call the transport nor warn when there is no url",
			base:  "",
			event: event(),
		},
		{
			name:  "NT-04b should not call the transport nor warn when UserIDs is nil",
			base:  baseURL,
			event: Event{Category: CategoryAccess},
		},
		{
			name:  "NT-04c should not call the transport nor warn when UserIDs is empty",
			base:  baseURL,
			event: Event{UserIDs: []uuid.UUID{}, Category: CategoryAccess},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusOK})
			c, logs := newClient(tc.base, "", tr)

			c.Notify(context.Background(), tc.event)
			_ = c.Close()

			assert.Empty(t, tr.Requests())
			assert.Empty(t, logs.All(), "un no-op no debe registrar avisos")
		})
	}
}

// Caso NT-05 · 5xx persistente
// Técnica: Transición de estados.
// Debe hacer / esperado: 3 intentos, mismo event_id, huecos ≥500 ms y ≥1 s, total ≥1,5 s, aviso
// attempts=3
// backoff lineal (500 ms, luego 1000 ms); al agotarse se registra 1 aviso con attempts=3.
// Sin R3 no se puede inyectar el sleep: se espera el backoff real (~1,5 s) y se verifica el espaciado
// con COTAS INFERIORES entre peticiones (no hay cotas superiores: serian inestables).
func TestNotify_NT05(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name             string
		status           int
		expectedAttempts int
		expectedFirstGap time.Duration
		expectedNextGap  time.Duration
		expectedTotal    time.Duration
	}{
		{
			name:             "should stop after 3 attempts with linear backoff and warn when the service keeps returning 503",
			status:           http.StatusServiceUnavailable,
			expectedAttempts: 3,
			expectedFirstGap: 500 * time.Millisecond,
			expectedNextGap:  time.Second,
			expectedTotal:    1500 * time.Millisecond,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := stub.NewTransport(stub.Reply{Status: tc.status})
			c, logs := newClient(baseURL, "", tr)
			start := time.Now()

			c.Notify(context.Background(), event())
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, tc.expectedAttempts)
			ids := map[string]bool{}
			for _, r := range reqs {
				ids[decodeEvent(t, r).EventID] = true
			}
			assert.Len(t, ids, 1, "los reintentos deben conservar el event_id")
			assert.GreaterOrEqual(t, reqs[1].At.Sub(reqs[0].At), tc.expectedFirstGap)
			assert.GreaterOrEqual(t, reqs[2].At.Sub(reqs[1].At), tc.expectedNextGap, "backoff lineal")
			assert.GreaterOrEqual(t, time.Since(start), tc.expectedTotal)
			rec := failureLog(logs)
			require.NotNil(t, rec, "aviso de agotamiento")
			assert.Equal(t, slog.LevelWarn, rec.Level)
			assert.Equal(t, int64(tc.expectedAttempts), rec.Attrs["attempts"])
		})
	}
}

// Caso NT-06 · error de red
// Técnica: Adivinación de errores.
// Debe hacer / esperado: 3 intentos, aviso con la causa
// Espera real de ~1,5 s (ver NT-05).
func TestNotify_NT06(t *testing.T) {
	t.Parallel()
	netErr := errors.New("connection refused")
	testCases := []struct {
		name             string
		err              error
		expectedAttempts int
	}{
		{
			name:             "should retry 3 times and warn with the cause when the network fails",
			err:              netErr,
			expectedAttempts: 3,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := stub.NewTransport(stub.Reply{Err: tc.err})
			c, logs := newClient(baseURL, "", tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			assert.Len(t, tr.Requests(), tc.expectedAttempts)
			rec := failureLog(logs)
			require.NotNil(t, rec)
			assert.Equal(t, int64(tc.expectedAttempts), rec.Attrs["attempts"])
			cause, _ := rec.Attrs["error"].(error)
			assert.ErrorIs(t, cause, tc.err, "el aviso debe incluir la causa de red")
		})
	}
}

// Caso NT-07 · 4xx
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: 1 intento, aviso attempts=1
func TestNotify_NT07(t *testing.T) {
	testCases := []struct {
		name             string
		status           int
		expectedAttempts int
	}{
		{
			name:             "should not retry and warn with attempts=1 when the service returns 400",
			status:           http.StatusBadRequest,
			expectedAttempts: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: tc.status})
			c, logs := newClient(baseURL, "", tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			assert.Len(t, tr.Requests(), tc.expectedAttempts)
			rec := failureLog(logs)
			require.NotNil(t, rec)
			assert.Equal(t, int64(tc.expectedAttempts), rec.Attrs["attempts"])
		})
	}
}

// Caso NT-08a-e · 200, 299, 300, 499, 500→200
// Técnica: Valores límite.
// Debe hacer / esperado: éxito sin aviso (200/299), rechazo con aviso y 1 intento (300/499), 2
// intentos (500)
// 300 y 499 = rechazo (1 intento, con aviso); 500 = se reintenta (2.º intento 200 → éxito).
func TestNotify_NT08(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name             string
		replies          []stub.Reply
		expectedAttempts int
		expectedWarning  bool
	}{
		{
			name:             "NT-08a should succeed without warning when the status is 200",
			replies:          []stub.Reply{{Status: 200}},
			expectedAttempts: 1,
		},
		{
			name:             "NT-08b should succeed without warning when the status is 299",
			replies:          []stub.Reply{{Status: 299}},
			expectedAttempts: 1,
		},
		{
			name:             "NT-08c should reject with a warning and one attempt when the status is 300",
			replies:          []stub.Reply{{Status: 300}},
			expectedAttempts: 1,
			expectedWarning:  true,
		},
		{
			name:             "NT-08d should reject with a warning and one attempt when the status is 499",
			replies:          []stub.Reply{{Status: 499}},
			expectedAttempts: 1,
			expectedWarning:  true,
		},
		{
			name:             "NT-08e should retry and succeed without warning when the status is 500 and then 200",
			replies:          []stub.Reply{{Status: 500}, {Status: 200}},
			expectedAttempts: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := stub.NewTransport(tc.replies...)
			c, logs := newClient(baseURL, "", tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			assert.Len(t, tr.Requests(), tc.expectedAttempts)
			assert.Equal(t, tc.expectedWarning, failureLog(logs) != nil, "%+v", logs.All())
		})
	}
}

// Caso NT-09 · éxito en 2.º intento
// Técnica: Transición de estados.
// Debe hacer / esperado: 2 llamadas, hueco ≥500 ms, sin aviso
// (backoff real, ver NT-05) y ningún aviso de fallo.
func TestNotify_NT09(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name             string
		replies          []stub.Reply
		expectedAttempts int
		expectedGap      time.Duration
	}{
		{
			name:             "should succeed without warning after a 500ms backoff when the first attempt fails and the second works",
			replies:          []stub.Reply{{Err: errors.New("reset by peer")}, {Status: http.StatusAccepted}},
			expectedAttempts: 2,
			expectedGap:      500 * time.Millisecond,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := stub.NewTransport(tc.replies...)
			c, logs := newClient(baseURL, "", tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, tc.expectedAttempts)
			assert.GreaterOrEqual(t, reqs[1].At.Sub(reqs[0].At), tc.expectedGap)
			assert.Nil(t, failureLog(logs), "no debia avisar fallo")
		})
	}
}

// Caso NT-10 · técnica: PE · condición: un EventID provisto se conserva (idempotencia del llamador);
// Source siempre lo fija el cliente, aunque el llamador envíe otro.
func TestNotify_NT10(t *testing.T) {
	testCases := []struct {
		name            string
		eventID         string
		source          string
		expectedEventID string
		expectedSource  string
	}{
		{
			name:            "should keep the provided event_id and force the client source when the caller sets both",
			eventID:         "evt-fijo-123",
			source:          "otro-servicio",
			expectedEventID: "evt-fijo-123",
			expectedSource:  Source,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusOK})
			c, _ := newClient(baseURL, "", tr)
			ev := event()
			ev.EventID, ev.Source = tc.eventID, tc.source

			c.Notify(context.Background(), ev)
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, 1)
			got := decodeEvent(t, reqs[0])
			assert.Equal(t, tc.expectedEventID, got.EventID)
			assert.Equal(t, tc.expectedSource, got.Source)
		})
	}
}

// Caso NT-10b · técnica: PE (propiedad) · condición: sin EventID, dos eventos reciben ids distintos.
func TestNotify_NT10b(t *testing.T) {
	testCases := []struct {
		name          string
		notifications int
	}{
		{
			name:          "should generate a different event_id for each event when none is provided",
			notifications: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: http.StatusOK})
			c, _ := newClient(baseURL, "", tr)

			for i := 0; i < tc.notifications; i++ {
				c.Notify(context.Background(), event())
			}
			_ = c.Close()

			reqs := tr.Requests()
			require.Len(t, reqs, tc.notifications)
			assert.NotEqual(t, decodeEvent(t, reqs[0]).EventID, decodeEvent(t, reqs[1]).EventID)
		})
	}
}

// Caso NT-11a/b · Close espera la entrega con reintento; Close sin trabajo
// Técnica: Transición de estados.
// Debe hacer / esperado: tras Close hay 2 peticiones; nil, idempotente
// (5xx, luego 202: Close debe esperar el backoff); y sin nada en vuelo retorna de inmediato con nil.
func TestClose_NT11(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name             string
		replies          []stub.Reply
		notify           bool
		expectedAttempts int
	}{
		{
			name:             "NT-11a should wait for the retry to finish when Close is called with a delivery in flight",
			replies:          []stub.Reply{{Status: 500}, {Status: 202}},
			notify:           true,
			expectedAttempts: 2,
		},
		{
			name:    "NT-11b should return nil twice when Close is called with nothing in flight",
			replies: []stub.Reply{{Status: 200}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := stub.NewTransport(tc.replies...)
			c, _ := newClient(baseURL, "", tr)
			if tc.notify {
				c.Notify(context.Background(), event())
			}

			assert.NoError(t, c.Close())
			assert.NoError(t, c.Close(), "Close repetido")

			assert.Len(t, tr.Requests(), tc.expectedAttempts, "tras Close debia estar terminada la entrega")
		})
	}
}

// Caso NT-12 · URL no construible
// Técnica: Adivinación de errores.
// Debe hacer / esperado: 0 llamadas al transporte, 1 intento, aviso
// 1 intento fallido sin transporte, sin reintento y con aviso (rama de http.NewRequest).
func TestNotify_NT12(t *testing.T) {
	testCases := []struct {
		name             string
		base             string
		expectedAttempts int64
	}{
		{
			name:             "should warn with attempts=1 and not reach the transport when the url cannot be built",
			base:             "http://host malo",
			expectedAttempts: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: 200})
			c, logs := newClient(tc.base, "", tr)

			c.Notify(context.Background(), event())
			_ = c.Close()

			assert.Empty(t, tr.Requests(), "no debia llegar al transporte")
			rec := failureLog(logs)
			require.NotNil(t, rec)
			assert.Equal(t, tc.expectedAttempts, rec.Attrs["attempts"])
		})
	}
}

// Caso NT-13 · Data no serializable
// Técnica: Adivinación de errores.
// Debe hacer / esperado: 0 llamadas, aviso "failed to encode event"
// event", sin llamar al transporte y sin bloquear al llamador.
func TestNotify_NT13(t *testing.T) {
	testCases := []struct {
		name        string
		data        map[string]any
		expectedMsg string
	}{
		{
			name:        "should discard the event and warn when its data cannot be serialized",
			data:        map[string]any{"bad": make(chan int)},
			expectedMsg: "notifier: failed to encode event",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := stub.NewTransport(stub.Reply{Status: 200})
			c, logs := newClient(baseURL, "", tr)
			ev := event()
			ev.Data = tc.data

			c.Notify(context.Background(), ev)
			_ = c.Close()

			assert.Empty(t, tr.Requests())
			recs := logs.All()
			require.Len(t, recs, 1)
			assert.Equal(t, tc.expectedMsg, recs[0].Msg)
			assert.Equal(t, CategoryVisitor, recs[0].Attrs["category"])
		})
	}
}

// Caso NT-14 · configuración por defecto
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: timeout 3 s, URL normalizada
func TestNew_NT14(t *testing.T) {
	testCases := []struct {
		name            string
		base            string
		secret          string
		expectedURL     string
		expectedTimeout time.Duration
	}{
		{
			name:            "should keep an empty url with a 3s timeout when the base is empty",
			base:            "",
			secret:          "x",
			expectedURL:     "",
			expectedTimeout: 3 * time.Second,
		},
		{
			name:            "should normalize the url when the base has trailing slashes",
			base:            baseURL + "//",
			expectedURL:     baseURL + "/internal/notifications",
			expectedTimeout: 3 * time.Second,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := New(tc.base, tc.secret, logger)

			assert.Equal(t, tc.expectedURL, c.url)
			assert.Equal(t, tc.expectedTimeout, c.http.Timeout)
			assert.Equal(t, tc.secret, c.secret)
		})
	}
}

// Caso NT-S1 · contrato HTTP real
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: método, ruta, cabeceras y cuerpo vistos por un servidor loopback; sin
// reintento en 202
// método, ruta, cabeceras y cuerpo llegan tal como los lee un servidor real, y un 202 no se reintenta.
func TestNotify_NTS1(t *testing.T) {
	testCases := []struct {
		name          string
		secret        string
		expectedCalls int32
		expectedPath  string
		expectedCtype string
	}{
		{
			name:          "should deliver method, path, headers and body as a real server reads them and not retry a 202",
			secret:        "s3cret",
			expectedCalls: 1,
			expectedPath:  "/internal/notifications",
			expectedCtype: "application/json",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			var (
				mu      sync.Mutex
				method  string
				path    string
				secret  string
				ctype   string
				rawBody []byte
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				method, path, secret, ctype, rawBody = r.Method, r.URL.Path, r.Header.Get("X-Internal-Secret"), r.Header.Get("Content-Type"), b
				mu.Unlock()
				w.WriteHeader(http.StatusAccepted)
			}))
			defer srv.Close()
			c := New(srv.URL+"/", tc.secret, logger)
			user := uuid.New()

			c.Notify(context.Background(), Event{UserIDs: []uuid.UUID{user}, Category: CategoryVisitor, Title: "t", Body: "b"})
			_ = c.Close()

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, tc.expectedCalls, calls.Load())
			assert.Equal(t, http.MethodPost, method)
			assert.Equal(t, tc.expectedPath, path)
			assert.Equal(t, tc.secret, secret)
			assert.Equal(t, tc.expectedCtype, ctype)
			var got Event
			require.NoError(t, json.NewDecoder(bytes.NewReader(rawBody)).Decode(&got))
			assert.Equal(t, Source, got.Source)
			assert.NotEmpty(t, got.EventID)
			assert.Equal(t, []uuid.UUID{user}, got.UserIDs)
		})
	}
}

// ── dobles y utilidades ─────────────────────────────────────────────────────

// logger es un DUMMY: llena la firma de New y no se verifica en los casos NT-E*.
var logger = slog.New(slog.DiscardHandler)

const baseURL = "http://notificaciones.test:8083"

// newClient arma un Client con el stub inyectado en el campo c.http del mismo paquete.
func newClient(base, secret string, tr *stub.Transport) (*Client, *spy.Log) {
	logs := &spy.Log{}
	c := New(base, secret, slog.New(logs))
	c.http = &http.Client{Transport: tr, Timeout: requestTimeout}
	return c, logs
}

func event() Event {
	return Event{UserIDs: []uuid.UUID{uuid.New()}, Category: CategoryVisitor, Title: "t", Body: "b"}
}

func decodeEvent(t *testing.T, r stub.SentRequest) Event {
	t.Helper()
	var e Event
	require.NoError(t, json.Unmarshal(r.Body, &e), "cuerpo no es JSON de Event: %s", r.Body)
	return e
}

// failureLog devuelve el aviso "event delivery failed" registrado (o nil si no hubo).
func failureLog(logs *spy.Log) *spy.LogRecord {
	for _, r := range logs.All() {
		if r.Msg == "notifier: event delivery failed" {
			r := r
			return &r
		}
	}
	return nil
}
