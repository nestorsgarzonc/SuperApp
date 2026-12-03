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

func TestBreakerReset_CB16(t *testing.T) {
	testCases := []struct {
		name             string
		run              func(t *testing.T) map[string]any
		expectedResponse map[string]any
	}{
		{
			name: "should close, clear failures and emit OPEN>CLOSED when it is reset from OPEN",
			run: func(t *testing.T) map[string]any {
				b, _, tr := newTestBreaker(1, time.Minute)
				_ = b.Do(context.Background(), fail)
				stateResult := b.Status().State

				b.Reset()

				st := b.Status()
				state2Result := st.State
				failuresResult := st.Failures == 0
				transitionsResult := *tr
				callsPassResult := (b.Do(context.Background(), ok)) == nil
				return map[string]any{
					"state":       stateResult,
					"state2":      state2Result,
					"failures":    failuresResult,
					"transitions": transitionsResult,
					"callsPass":   callsPassResult,
				}
			},
			expectedResponse: map[string]any{
				"state":       Open,
				"state2":      Closed,
				"failures":    true,
				"transitions": []string{"CLOSED>OPEN", "OPEN>CLOSED"},
				"callsPass":   true,
			},
		},
		{
			name: "should clear failures without emitting a transition when it is reset from CLOSED with accumulated failures",
			run: func(t *testing.T) map[string]any {
				b, _, tr := newTestBreaker(3, time.Minute)
				_ = b.Do(context.Background(), fail)
				_ = b.Do(context.Background(), fail)

				b.Reset()

				st := b.Status()
				failuresResult := st.Failures == 0
				stateResult := st.State
				noTransitionsResult := len(*tr) == 0
				return map[string]any{
					"failures":      failuresResult,
					"state":         stateResult,
					"noTransitions": noTransitionsResult,
				}
			},
			expectedResponse: map[string]any{
				"failures":      true,
				"state":         Closed,
				"noTransitions": true,
			},
		},
		{
			name: "should release the in-flight probe when the operator resets during the probe",
			run: func(t *testing.T) map[string]any {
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

				callsPassResult := (b.Do(context.Background(), ok)) == nil
				close(release)
				wg.Wait()
				return map[string]any{
					"callsPass": callsPassResult,
				}
			},
			expectedResponse: map[string]any{
				"callsPass": true,
			},
		},
		{
			name: "should log both transitions when System.ResetBreaker resets an open circuit",
			run: func(t *testing.T) map[string]any {
				logs := &logSpy{}
				sys := New(stubClient{issueErr: errBoom}, Config{Failures: 1, OpenFor: time.Minute, CallTimeout: time.Second}, slog.New(logs))
				_, _ = sys.Issue(context.Background())

				sys.ResetBreaker()

				stateResult := sys.Availability().State
				loggedTransitionsResult := len(logs.msgs())
				return map[string]any{
					"state":             stateResult,
					"loggedTransitions": loggedTransitionsResult,
				}
			},
			expectedResponse: map[string]any{
				"state":             "CLOSED",
				"loggedTransitions": 2,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			response := tc.run(t)

			assert.Equal(t, tc.expectedResponse, response)
		})
	}
}

func TestConfigWithDefaults_CB17(t *testing.T) {
	def := Config{Failures: 3, OpenFor: 10 * time.Second, CallTimeout: 800 * time.Millisecond, MaxConcurrent: 32}
	testCases := []struct {
		name     string
		input    Config
		expected Config
	}{
		{
			name:     "should apply the defaults when every value is zero",
			input:    Config{},
			expected: def,
		},
		{
			name:     "should apply the defaults when every value is negative",
			input:    Config{Failures: -1, OpenFor: -time.Second, CallTimeout: -time.Second, MaxConcurrent: -5},
			expected: def,
		},
		{
			name:     "should keep the values when they are at the lowest valid bound",
			input:    Config{Failures: 1, OpenFor: time.Nanosecond, CallTimeout: time.Nanosecond, MaxConcurrent: 1},
			expected: Config{Failures: 1, OpenFor: time.Nanosecond, CallTimeout: time.Nanosecond, MaxConcurrent: 1},
		},
		{
			name:     "should keep the values when they are custom",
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

func TestUnavailableError_CB18(t *testing.T) {
	e := &UnavailableError{Cause: CauseTimeout}
	testCases := []struct {
		name             string
		response         any
		expectedResponse any
	}{
		{
			name:             "should format the message with the cause when Error is called",
			response:         e.Error(),
			expectedResponse: "qr system unavailable (TIMEOUT)",
		},
		{
			name:             "should match ErrUnavailable when errors.Is is used",
			response:         errors.Is(e, ErrUnavailable),
			expectedResponse: true,
		},
		{
			name:             "should not match an unrelated error when errors.Is is used",
			response:         errors.Is(e, errors.New("otro")),
			expectedResponse: false,
		},
		{
			name:             "should not match context.Canceled when errors.Is is used",
			response:         errors.Is(e, context.Canceled),
			expectedResponse: false,
		},
		{
			name:             "should be detectable when it is wrapped inside another error",
			response:         errors.Is(errors.Join(errBoom, e), ErrUnavailable),
			expectedResponse: true,
		},
		{
			name:             "should print CLOSED when the state is Closed",
			response:         Closed.String(),
			expectedResponse: "CLOSED",
		},
		{
			name:             "should print OPEN when the state is Open",
			response:         Open.String(),
			expectedResponse: "OPEN",
		},
		{
			name:             "should print HALF_OPEN when the state is HalfOpen",
			response:         HalfOpen.String(),
			expectedResponse: "HALF_OPEN",
		},
		{
			name:             "should print CLOSED when the state is unknown",
			response:         State(99).String(),
			expectedResponse: "CLOSED",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expectedResponse, tc.response)
		})
	}
}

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
			name:              "should round up to 2 seconds when 2s are left",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor - 2*time.Second,
			expectedState:     "OPEN",
			expectedSeconds:   2,
			expectedFallback:  "PRE_AUTH",
			expectedAvailable: false,
		},
		{
			name:              "should round up to 2 seconds when 1.5s are left",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor - 1500*time.Millisecond,
			expectedState:     "OPEN",
			expectedSeconds:   2,
			expectedFallback:  "PRE_AUTH",
			expectedAvailable: false,
		},
		{
			name:              "should round up to 2 seconds when 1s plus 1ns are left",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor - (time.Second + 1),
			expectedState:     "OPEN",
			expectedSeconds:   2,
			expectedFallback:  "PRE_AUTH",
			expectedAvailable: false,
		},
		{
			name:              "should report 1 second when exactly 1s is left",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor - time.Second,
			expectedState:     "OPEN",
			expectedSeconds:   1,
			expectedFallback:  "PRE_AUTH",
			expectedAvailable: false,
		},
		{
			name:              "should report 1 second when 1ms is left",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor - time.Millisecond,
			expectedState:     "OPEN",
			expectedSeconds:   1,
			expectedFallback:  "PRE_AUTH",
			expectedAvailable: false,
		},
		{
			name:              "should report 1 second when 1ns is left",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor - 1,
			expectedState:     "OPEN",
			expectedSeconds:   1,
			expectedFallback:  "PRE_AUTH",
			expectedAvailable: false,
		},
		{
			name:              "should report no wait when the circuit is CLOSED",
			client:            stubClient{},
			cfg:               Config{Failures: 1},
			expectedAvailable: true,
			expectedState:     "CLOSED",
			expectedSeconds:   0,
			expectedFallback:  "",
		},
		{
			name:              "should report HALF_OPEN available without wait when the cool-down is over",
			client:            stubClient{issueErr: errBoom},
			cfg:               Config{Failures: 1, OpenFor: openFor},
			failFirst:         true,
			advance:           openFor,
			expectedAvailable: true,
			expectedState:     "HALF_OPEN",
			expectedSeconds:   0,
			expectedFallback:  "",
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
			name:              "should report a simulated UP mode and expose the simulator when the client is a Simulator",
			client:            &Simulator{},
			expectedSimulated: true,
			expectedMode:      ModeUp,
			expectedSimulator: true,
			expectedFailures:  0,
		},
		{
			name:              "should report a simulated DOWN mode when the Simulator is down",
			client:            down,
			expectedSimulated: true,
			expectedMode:      ModeDown,
			expectedSimulator: true,
			expectedFailures:  0,
		},
		{
			name:              "should report neither simulation nor simulator when the client is Local",
			client:            Local{},
			expectedSimulated: false,
			expectedMode:      "",
			expectedFailures:  0,
			expectedSimulator: false,
		},
		{
			name:              "should reflect the accumulated failures when scans fail",
			client:            stubClient{scanErr: errBoom},
			scans:             2,
			expectedFailures:  2,
			expectedSimulated: false,
			expectedMode:      "",
			expectedSimulator: false,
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

func TestBreaker_CB22(t *testing.T) {
	testCases := []struct {
		name          string
		cancelFirst   bool
		checkInflight bool

		expectedInflight int
		expectedCause    string
	}{
		{
			name:             "should leave inflight at 0 and then reject the 2nd call as OVERLOADED when the probe starts from OPEN",
			checkInflight:    true,
			expectedInflight: 0,
			expectedCause:    CauseOverloaded,
		},
		{
			name:             "should reject the 2nd call as OVERLOADED when the probe starts from HALF_OPEN after a cancellation",
			cancelFirst:      true,
			expectedInflight: 0,
			expectedCause:    CauseOverloaded,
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
				assert.Equal(t, tc.expectedInflight, inflight, "inflight tras el probe")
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
				assert.Equal(t, tc.expectedCause, ue.Cause)
			}
			close(release)
			wg.Wait()
		})
	}
}

func TestLocalIssue_CB23(t *testing.T) {
	testCases := []struct {
		name  string
		codes int

		expectedUniqueCodes int
		expectedScanErr     error
	}{
		{
			name:                "should issue distinct well-formed 64-hex codes and scan without error when Local is used",
			codes:               2,
			expectedUniqueCodes: 2,
			expectedScanErr:     nil,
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

			assert.Len(t, seen, tc.expectedUniqueCodes)
			assert.ErrorIs(t, l.Scan(context.Background()), tc.expectedScanErr)
		})
	}
}

func TestSimulator_CB24(t *testing.T) {
	testCases := []struct {
		name             string
		run              func(t *testing.T) map[string]any
		expectedResponse map[string]any
	}{
		{
			name: "should start in UP mode and not block when it issues and scans",
			run: func(t *testing.T) map[string]any {
				sim := &Simulator{}
				modeResult := sim.Mode()
				testutil.Within(t, 2*time.Second, func() {
					code, err := sim.Issue(context.Background())
					assert.NoError(t, err)
					assert.Regexp(t, hex64, code)
					assert.NoError(t, sim.Scan(context.Background()))
				})
				return map[string]any{
					"mode": modeResult,
				}
			},
			expectedResponse: map[string]any{
				"mode": ModeUp,
			},
		},
		{
			name: "should reflect SetMode when the mode is DOWN",
			run: func(t *testing.T) map[string]any {
				sim := &Simulator{}
				sim.SetMode(ModeDown)
				modeResult := sim.Mode()
				return map[string]any{
					"mode": modeResult,
				}
			},
			expectedResponse: map[string]any{
				"mode": ModeDown,
			},
		},
		{
			name: "should behave as UP when the mode is unknown",
			run: func(t *testing.T) map[string]any {
				sim := &Simulator{}
				sim.SetMode(ModeDown)
				sim.SetMode("cualquier-cosa")
				modeResult := sim.Mode()
				return map[string]any{
					"mode": modeResult,
				}
			},
			expectedResponse: map[string]any{
				"mode": ModeUp,
			},
		},
		{
			name: "should release Issue and Scan with Canceled when DOWN and the caller context is cancelled",
			run: func(t *testing.T) map[string]any {
				sim := &Simulator{}
				sim.SetMode(ModeDown)
				ctx, cancel := context.WithCancel(context.Background())
				errc := make(chan error, 2)
				go func() { _, err := sim.Issue(ctx); errc <- err }()
				go func() { errc <- sim.Scan(ctx) }()

				cancel()

				canceled := 0
				for i := 0; i < 2; i++ {
					select {
					case err := <-errc:
						if errors.Is(err, context.Canceled) {
							canceled++
						}
					case <-time.After(2 * time.Second):
						assert.Fail(t, "DOWN no se libero al cancelar el contexto")
					}
				}
				return map[string]any{"canceledCalls": canceled}
			},
			expectedResponse: map[string]any{"canceledCalls": 2},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			response := tc.run(t)

			assert.Equal(t, tc.expectedResponse, response)
		})
	}
}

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
			name:               "should return the issued code and scan without error when the client works",
			client:             stubClient{},
			cfg:                Config{Failures: 3},
			expectedCode:       "code",
			expectedErr:        false,
			expectedRetryAfter: 0,
		},
		{
			name:               "should translate client errors into UnavailableError with cause ERROR when the client fails",
			client:             stubClient{issueErr: errBoom, scanErr: errBoom},
			cfg:                Config{Failures: 9},
			expectedErr:        true,
			expectedRetryAfter: 10 * time.Second,
			expectedCode:       "",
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
