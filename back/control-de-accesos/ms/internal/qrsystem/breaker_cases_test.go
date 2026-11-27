package qrsystem

import (
	"context"
	"controldeaccesos/internal/testutil"
	"errors"
	"log/slog"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Caso CB-16a-d · Reset desde OPEN / CLOSED con fallos / con probe en vuelo / vía
// System.ResetBreaker
// Técnica: Transición de estados.
// Debe hacer / esperado: CLOSED, failures=0, transición OPEN>CLOSED (logs), sin transición
// CLOSED>CLOSED, probe liberado, aviso en logger
// de onChange registra OPEN>CLOSED; Reset en CLOSED no emite transición; ResetBreaker de System delega.
func TestBreakerReset_CB16(t *testing.T) {
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "CB-16a should close, clear failures and emit OPEN>CLOSED when it is reset from OPEN",
			run: func(t *testing.T) {
				b, _, tr := newTestBreaker(1, time.Minute)
				_ = b.Do(context.Background(), fail)
				require.Equal(t, Open, b.Status().State, "precondicion: debia estar OPEN")

				b.Reset()

				st := b.Status()
				assert.Equal(t, Closed, st.State)
				assert.Zero(t, st.Failures)
				assert.Equal(t, []string{"CLOSED>OPEN", "OPEN>CLOSED"}, *tr)
				assert.NoError(t, b.Do(context.Background(), ok), "tras Reset las llamadas deben pasar")
			},
		},
		{
			name: "CB-16b should clear failures without emitting a transition when it is reset from CLOSED with accumulated failures",
			run: func(t *testing.T) {
				b, _, tr := newTestBreaker(3, time.Minute)
				_ = b.Do(context.Background(), fail)
				_ = b.Do(context.Background(), fail)

				b.Reset()

				st := b.Status()
				assert.Zero(t, st.Failures)
				assert.Equal(t, Closed, st.State)
				assert.Empty(t, *tr, "CLOSED>CLOSED no es transicion")
			},
		},
		{
			name: "CB-16c should release the in-flight probe when the operator resets during the probe",
			run: func(t *testing.T) {
				b, clk, _ := newTestBreaker(1, time.Second)
				_ = b.Do(context.Background(), fail)
				clk.Advance(2 * time.Second)
				started, release := make(chan struct{}), make(chan struct{})
				var wg sync.WaitGroup
				wg.Add(1)
				go func() {
					defer wg.Done()
					_ = b.Do(context.Background(), func(context.Context) error { close(started); <-release; return nil })
				}()
				<-started

				b.Reset() // operador cierra mientras el probe sigue en vuelo

				assert.NoError(t, b.Do(context.Background(), ok), "tras Reset no debe quedar probe retenido")
				close(release)
				wg.Wait()
			},
		},
		{
			name: "CB-16d should log both transitions when System.ResetBreaker resets an open circuit",
			run: func(t *testing.T) {
				logs := &logSpy{}
				sys := New(stubClient{issueErr: errBoom}, Config{Failures: 1, OpenFor: time.Minute, CallTimeout: time.Second}, slog.New(logs))
				_, _ = sys.Issue(context.Background())

				sys.ResetBreaker()

				assert.Equal(t, "CLOSED", sys.Availability().State)
				assert.Len(t, logs.msgs(), 2, "esperaba avisos CLOSED>OPEN y OPEN>CLOSED")
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// Caso CB-17a-d · ceros, negativos, límites 1, valores propios
// Técnica: Partición en clases de equivalencia, Valores límite.
// Debe hacer / esperado: 3/10 s/800 ms/32 o se conservan
// y conserva los valores >=1 (límites 0, 1 y -1).
func TestConfigWithDefaults_CB17(t *testing.T) {
	def := Config{Failures: 3, OpenFor: 10 * time.Second, CallTimeout: 800 * time.Millisecond, MaxConcurrent: 32}
	testCases := []struct {
		name     string
		input    Config
		expected Config
	}{
		{
			name:     "CB-17a should apply the defaults when every value is zero",
			input:    Config{},
			expected: def,
		},
		{
			name:     "CB-17b should apply the defaults when every value is negative",
			input:    Config{Failures: -1, OpenFor: -time.Second, CallTimeout: -time.Second, MaxConcurrent: -5},
			expected: def,
		},
		{
			name:     "CB-17c should keep the values when they are at the lowest valid bound",
			input:    Config{Failures: 1, OpenFor: time.Nanosecond, CallTimeout: time.Nanosecond, MaxConcurrent: 1},
			expected: Config{Failures: 1, OpenFor: time.Nanosecond, CallTimeout: time.Nanosecond, MaxConcurrent: 1},
		},
		{
			name:     "CB-17d should keep the values when they are custom",
			input:    Config{Failures: 7, OpenFor: time.Minute, CallTimeout: 2 * time.Second, MaxConcurrent: 4},
			expected: Config{Failures: 7, OpenFor: time.Minute, CallTimeout: 2 * time.Second, MaxConcurrent: 4},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.input.withDefaults()

			assert.Equal(t, tc.expected, got)
		})
	}
}

// Caso CB-18 · Error(), Is, State.String (incl. desconocido)
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: "qr system unavailable (TIMEOUT)"; Is(ErrUnavailable) true, Is(otro)
// false
func TestUnavailableError_CB18(t *testing.T) {
	e := &UnavailableError{Cause: CauseTimeout}

	t.Run("error and matching", func(t *testing.T) {
		testCases := []struct {
			name  string
			check func(t *testing.T)
		}{
			{
				name:  "should format the message with the cause when Error is called",
				check: func(t *testing.T) { assert.Equal(t, "qr system unavailable (TIMEOUT)", e.Error()) },
			},
			{
				name:  "should match ErrUnavailable when errors.Is is used",
				check: func(t *testing.T) { assert.ErrorIs(t, e, ErrUnavailable) },
			},
			{
				name: "should not match other errors when errors.Is is used",
				check: func(t *testing.T) {
					assert.NotErrorIs(t, e, errors.New("otro"))
					assert.NotErrorIs(t, e, context.Canceled)
				},
			},
			{
				name:  "should be detectable when it is wrapped inside another error",
				check: func(t *testing.T) { assert.ErrorIs(t, errors.Join(errBoom, e), ErrUnavailable) },
			},
		}
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) { tc.check(t) })
		}
	})

	t.Run("state strings", func(t *testing.T) {
		testCases := []struct {
			name     string
			state    State
			expected string
		}{
			{
				name:     "should print CLOSED when the state is Closed",
				state:    Closed,
				expected: "CLOSED",
			},
			{
				name:     "should print OPEN when the state is Open",
				state:    Open,
				expected: "OPEN",
			},
			{
				name:     "should print HALF_OPEN when the state is HalfOpen",
				state:    HalfOpen,
				expected: "HALF_OPEN",
			},
			{
				name:     "should print CLOSED when the state is unknown",
				state:    State(99),
				expected: "CLOSED",
			},
		}
		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) { assert.Equal(t, tc.expected, tc.state.String()) })
		}
	})
}

// Caso CB-19a-h · quedan 2 s/1,5 s/1 s+1 ns/1 s/1 ms/1 ns; CLOSED; HALF_OPEN
// Técnica: Valores límite.
// Debe hacer / esperado: 2/2/2/1/1/1 en Availability y Detail; 0 si no OPEN
// en Detail (system.go:128 y :143): 2 s→2, 1,5 s→2, 1 s+1 ns→2, 1 s→1, 1 ms→1; 0 si no está OPEN.
func TestSystemAvailability_CB19(t *testing.T) {
	const openFor = 10 * time.Second
	testCases := []struct {
		name              string
		client            Client
		cfg               Config
		failFirst         bool
		left              time.Duration // tiempo restante del enfriamiento; -1 = no avanzar el reloj
		advance           time.Duration
		expectedAvailable bool
		expectedState     string
		expectedSeconds   int
		expectedFallback  string
	}{
		{
			name:             "CB-19a should round up to 2 seconds when 2s are left",
			client:           stubClient{issueErr: errBoom},
			cfg:              Config{Failures: 1, OpenFor: openFor},
			failFirst:        true,
			advance:          openFor - 2*time.Second,
			expectedState:    "OPEN",
			expectedSeconds:  2,
			expectedFallback: "PRE_AUTH",
		},
		{
			name:             "CB-19b should round up to 2 seconds when 1.5s are left",
			client:           stubClient{issueErr: errBoom},
			cfg:              Config{Failures: 1, OpenFor: openFor},
			failFirst:        true,
			advance:          openFor - 1500*time.Millisecond,
			expectedState:    "OPEN",
			expectedSeconds:  2,
			expectedFallback: "PRE_AUTH",
		},
		{
			name:             "CB-19c should round up to 2 seconds when 1s plus 1ns are left",
			client:           stubClient{issueErr: errBoom},
			cfg:              Config{Failures: 1, OpenFor: openFor},
			failFirst:        true,
			advance:          openFor - (time.Second + 1),
			expectedState:    "OPEN",
			expectedSeconds:  2,
			expectedFallback: "PRE_AUTH",
		},
		{
			name:             "CB-19d should report 1 second when exactly 1s is left",
			client:           stubClient{issueErr: errBoom},
			cfg:              Config{Failures: 1, OpenFor: openFor},
			failFirst:        true,
			advance:          openFor - time.Second,
			expectedState:    "OPEN",
			expectedSeconds:  1,
			expectedFallback: "PRE_AUTH",
		},
		{
			name:             "CB-19e should report 1 second when 1ms is left",
			client:           stubClient{issueErr: errBoom},
			cfg:              Config{Failures: 1, OpenFor: openFor},
			failFirst:        true,
			advance:          openFor - time.Millisecond,
			expectedState:    "OPEN",
			expectedSeconds:  1,
			expectedFallback: "PRE_AUTH",
		},
		{
			name:             "CB-19f should report 1 second when 1ns is left",
			client:           stubClient{issueErr: errBoom},
			cfg:              Config{Failures: 1, OpenFor: openFor},
			failFirst:        true,
			advance:          openFor - 1,
			expectedState:    "OPEN",
			expectedSeconds:  1,
			expectedFallback: "PRE_AUTH",
		},
		{
			name:              "CB-19g should report no wait when the circuit is CLOSED",
			client:            stubClient{},
			cfg:               Config{Failures: 1},
			expectedAvailable: true,
			expectedState:     "CLOSED",
		},
		{
			name:              "CB-19h should report HALF_OPEN available without wait when the cool-down is over",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor,
			expectedAvailable: true,
			expectedState:     "HALF_OPEN",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sys, clk := newTestSystem(tc.client, tc.cfg)
			if tc.failFirst {
				_, _ = sys.Issue(context.Background())
			}
			clk.Advance(tc.advance)

			a := sys.Availability()
			d := sys.Detail()

			assert.Equal(t, tc.expectedAvailable, a.Available)
			assert.Equal(t, tc.expectedState, a.State)
			assert.Equal(t, tc.expectedFallback, a.Fallback)
			assert.Equal(t, tc.expectedSeconds, a.RetryAfterSeconds, "Availability.RetryAfterSeconds")
			assert.Equal(t, tc.expectedState, d.State)
			assert.Equal(t, tc.expectedSeconds, d.RetryAfterSeconds, "Detail.RetryAfterSeconds")
		})
	}
}

// Caso CB-20a-d · Simulator UP/DOWN, Local, fallos acumulados
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: Simulated, Mode, Simulator()
// Simulator() solo devuelve el simulador cuando el cliente lo es; Failures se refleja.
func TestSystemDetail_CB20(t *testing.T) {
	down := &Simulator{}
	down.SetMode(ModeDown)
	testCases := []struct {
		name              string
		client            Client
		scans             int
		expectedSimulated bool
		expectedMode      string
		expectedFailures  int
		expectedSimulator bool
	}{
		{
			name:              "CB-20a should report a simulated UP mode and expose the simulator when the client is a Simulator",
			client:            &Simulator{},
			expectedSimulated: true,
			expectedMode:      ModeUp,
			expectedSimulator: true,
		},
		{
			name:              "CB-20b should report a simulated DOWN mode when the Simulator is down",
			client:            down,
			expectedSimulated: true,
			expectedMode:      ModeDown,
			expectedSimulator: true,
		},
		{
			name:   "CB-20c should report neither simulation nor simulator when the client is Local",
			client: Local{},
		},
		{
			name:             "CB-20d should reflect the accumulated failures when scans fail",
			client:           stubClient{scanErr: errBoom},
			scans:            2,
			expectedFailures: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sys, _ := newTestSystem(tc.client, Config{Failures: 5})
			for i := 0; i < tc.scans; i++ {
				_ = sys.Scan(context.Background())
			}

			d := sys.Detail()
			sim, ok := sys.Simulator()

			assert.Equal(t, tc.expectedSimulated, d.Simulated)
			assert.Equal(t, tc.expectedMode, d.Mode)
			assert.Equal(t, "CLOSED", d.State)
			assert.Equal(t, tc.expectedFailures, d.Failures)
			assert.Equal(t, tc.expectedSimulator, ok)
			assert.Equal(t, tc.expectedSimulator, sim != nil)
		})
	}
}

// Caso CB-21 · probe cancelado en HALF_OPEN
// Técnica: Transición de estados, Adivinación de errores.
// Debe hacer / esperado: no cuenta fallo; el siguiente llamado es probe y cierra
// `probing`: el siguiente llamado vuelve a ser probe (se ejecuta), no se rechaza como CIRCUIT_OPEN.
func TestBreaker_CB21(t *testing.T) {
	testCases := []struct {
		name                string
		expectedTransitions []string
	}{
		{
			name:                "should not count a failure and let the next call be a valid probe when the probe is cancelled",
			expectedTransitions: []string{"CLOSED>OPEN", "OPEN>HALF_OPEN", "HALF_OPEN>CLOSED"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, clk, tr := newTestBreaker(1, 10*time.Second)
			_ = b.Do(context.Background(), fail)
			clk.Advance(11 * time.Second)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			err := b.Do(ctx, func(c context.Context) error { return c.Err() })

			assert.ErrorIs(t, err, context.Canceled, "el probe cancelado debe devolver Canceled")
			st := b.Status()
			assert.Equal(t, 1, st.Failures, "cancelar el probe no debe contar como fallo")
			assert.Equal(t, HalfOpen, st.State, "cancelar el probe no debe cerrar")
			calls := 0
			err = b.Do(context.Background(), func(context.Context) error { calls++; return nil })
			assert.NoError(t, err, "el siguiente llamado debia ser un probe valido")
			assert.Equal(t, 1, calls)
			assert.Equal(t, Closed, b.Status().State)
			assert.Equal(t, tc.expectedTransitions, *tr)
		})
	}
}

// Caso CB-22a/b · inflight del probe (desde OPEN y desde HALF_OPEN)
// Técnica: Adivinación de errores.
// Debe hacer / esperado: MaxConcurrent=1: inflight=0 tras probe; 1 llamada bloqueada → la 2.ª
// OVERLOADED
// exitoso el contador inflight vuelve a 0: una llamada bloqueada ocupa el único cupo y la 2.ª es OVERLOADED.
// Si el probe no incrementara inflight, release() lo dejaría en -1 y la 2.ª pasaría.
func TestBreaker_CB22(t *testing.T) {
	testCases := []struct {
		name          string
		cancelFirst   bool
		checkInflight bool
	}{
		{
			name:          "CB-22a should leave inflight at 0 and then reject the 2nd call as OVERLOADED when the probe starts from OPEN",
			checkInflight: true,
		},
		{
			name:        "CB-22b should reject the 2nd call as OVERLOADED when the probe starts from HALF_OPEN after a cancellation",
			cancelFirst: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			clk := &clock{t: time.Unix(1_700_000_000, 0)}
			b := NewBreaker(Config{Failures: 1, OpenFor: 10 * time.Second, CallTimeout: time.Second, MaxConcurrent: 1}, nil)
			b.now = clk.Now
			_ = b.Do(context.Background(), fail)
			clk.Advance(11 * time.Second)
			if tc.cancelFirst {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				_ = b.Do(ctx, func(c context.Context) error { return c.Err() }) // probe cancelado, estado HALF_OPEN
			}

			require.NoError(t, b.Do(context.Background(), ok), "probe")

			if tc.checkInflight {
				b.mu.Lock()
				inflight := b.inflight
				b.mu.Unlock()
				assert.Zero(t, inflight, "inflight tras el probe")
			}
			started, release := make(chan struct{}), make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = b.Do(context.Background(), func(context.Context) error { close(started); <-release; return nil })
			}()
			<-started
			err := b.Do(context.Background(), ok)
			var ue *UnavailableError
			if assert.ErrorAs(t, err, &ue, "la 2.ª llamada debia ser OVERLOADED") {
				assert.Equal(t, CauseOverloaded, ue.Cause)
			}
			close(release)
			wg.Wait()
		})
	}
}

// Caso CB-23 · Local.Issue
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: ^[0-9a-f]{64}$, dos llamadas distintas, Scan nil
// producen códigos distintos (el aleatorio se verifica por propiedad, no por valor); Local.Scan es nil.
func TestLocalIssue_CB23(t *testing.T) {
	testCases := []struct {
		name  string
		codes int
	}{
		{
			name:  "should issue distinct well-formed 64-hex codes and scan without error when Local is used",
			codes: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var l Local
			seen := map[string]bool{}

			for i := 0; i < tc.codes; i++ {
				code, err := l.Issue(context.Background())
				require.NoError(t, err)
				assert.Regexp(t, hex64, code)
				assert.False(t, seen[code], "dos codigos consecutivos no pueden coincidir: %q", code)
				seen[code] = true
			}

			assert.NoError(t, l.Scan(context.Background()))
		})
	}
}

// Caso CB-24 · Simulator UP/DOWN/modo desconocido
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: sin bloqueo; DOWN se libera con ctx cancelado (Canceled)
// Mode refleja SetMode y un modo desconocido equivale a UP; DOWN se libera al cancelar el contexto del llamador.
func TestSimulator_CB24(t *testing.T) {
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should start in UP mode and not block when it issues and scans",
			run: func(t *testing.T) {
				sim := &Simulator{}
				assert.Equal(t, ModeUp, sim.Mode())
				testutil.Within(t, 2*time.Second, func() {
					code, err := sim.Issue(context.Background())
					assert.NoError(t, err)
					assert.Regexp(t, hex64, code)
					assert.NoError(t, sim.Scan(context.Background()))
				})
			},
		},
		{
			name: "should reflect SetMode when the mode is DOWN",
			run: func(t *testing.T) {
				sim := &Simulator{}
				sim.SetMode(ModeDown)
				assert.Equal(t, ModeDown, sim.Mode())
			},
		},
		{
			name: "should behave as UP when the mode is unknown",
			run: func(t *testing.T) {
				sim := &Simulator{}
				sim.SetMode(ModeDown)
				sim.SetMode("cualquier-cosa")
				assert.Equal(t, ModeUp, sim.Mode())
			},
		},
		{
			name: "should release Issue and Scan with Canceled when DOWN and the caller context is cancelled",
			run: func(t *testing.T) {
				sim := &Simulator{}
				sim.SetMode(ModeDown)
				ctx, cancel := context.WithCancel(context.Background())
				errc := make(chan error, 2)
				go func() { _, err := sim.Issue(ctx); errc <- err }()
				go func() { errc <- sim.Scan(ctx) }()

				cancel()

				for i := 0; i < 2; i++ {
					select {
					case err := <-errc:
						assert.ErrorIs(t, err, context.Canceled)
					case <-time.After(2 * time.Second):
						assert.Fail(t, "DOWN no se libero al cancelar el contexto")
					}
				}
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// Caso CB-25 · System.Issue/Scan delegan y traducen errores
// Técnica: Partición en clases de equivalencia.
// Debe hacer / esperado: código emitido; error → UnavailableError{ERROR, RetryAfter=OpenFor}
// el código emitido y los errores se traducen en *UnavailableError{ERROR}.
func TestSystem_CB25(t *testing.T) {
	testCases := []struct {
		name               string
		client             Client
		cfg                Config
		expectedCode       string
		expectedErr        bool
		expectedRetryAfter time.Duration
	}{
		{
			name:         "should return the issued code and scan without error when the client works",
			client:       stubClient{},
			cfg:          Config{Failures: 3},
			expectedCode: "code",
		},
		{
			name:               "should translate client errors into UnavailableError with cause ERROR when the client fails",
			client:             stubClient{issueErr: errBoom, scanErr: errBoom},
			cfg:                Config{Failures: 9},
			expectedErr:        true,
			expectedRetryAfter: 10 * time.Second,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sys, _ := newTestSystem(tc.client, tc.cfg)

			code, issueErr := sys.Issue(context.Background())
			scanErr := sys.Scan(context.Background())

			assert.Equal(t, tc.expectedCode, code)
			if !tc.expectedErr {
				assert.NoError(t, issueErr)
				assert.NoError(t, scanErr)
				return
			}
			var ue *UnavailableError
			require.ErrorAs(t, issueErr, &ue)
			assert.Equal(t, CauseError, ue.Cause)
			require.ErrorAs(t, scanErr, &ue)
			assert.Equal(t, CauseError, ue.Cause)
			assert.Equal(t, tc.expectedRetryAfter, ue.RetryAfter)
		})
	}
}

// ── dobles y utilidades ─────────────────────────────────────────────────────

// stubClient es un STUB de Client: responde con errores fijos, sin red ni espera.
// Supuesto: un Client real respeta ctx; aqui no hace falta porque nunca bloquea.
type stubClient struct {
	issueErr error
	scanErr  error
}

func (c stubClient) Issue(context.Context) (string, error) {
	if c.issueErr != nil {
		return "", c.issueErr
	}
	return "code", nil
}
func (c stubClient) Scan(context.Context) error { return c.scanErr }

// transitionLog es un SPY del callback onChange (seguro ante concurrencia).
type transitionLog struct {
	mu  sync.Mutex
	got []string
}

func (l *transitionLog) record(from, to State) {
	l.mu.Lock()
	l.got = append(l.got, from.String()+">"+to.String())
	l.mu.Unlock()
}

func (l *transitionLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.got...)
}

// newTestSystem arma un System con reloj falso (sys.breaker.now) y un Client stub.
func newTestSystem(c Client, cfg Config) (*System, *clock) {
	if cfg.CallTimeout == 0 {
		cfg.CallTimeout = time.Second
	}
	sys := New(c, cfg, nil)
	clk := &clock{t: time.Unix(1_700_000_000, 0)}
	sys.breaker.now = clk.Now
	return sys, clk
}

// logSpy es un SPY de slog.Handler que registra "from>to" de cada transicion del breaker.
type logSpy struct {
	mu   sync.Mutex
	list []string
}

func (l *logSpy) Enabled(context.Context, slog.Level) bool { return true }
func (l *logSpy) Handle(_ context.Context, r slog.Record) error {
	var from, to string
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "from":
			from = a.Value.String()
		case "to":
			to = a.Value.String()
		}
		return true
	})
	l.mu.Lock()
	l.list = append(l.list, from+">"+to)
	l.mu.Unlock()
	return nil
}
func (l *logSpy) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logSpy) WithGroup(string) slog.Handler      { return l }
func (l *logSpy) msgs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.list...)
}

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)
