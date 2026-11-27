package qrsystem

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Caso CB-E01..E15 · los 15 existentes
// Técnica: Transición de estados, Partición en clases de equivalencia, Adivinación de errores.
// Debe hacer / esperado: sin cambio de lógica (CB-E12 refactorizado, ver abajo)
func TestCBE01_AbreTrasFallosConsecutivos(t *testing.T) {
	testCases := []struct {
		name                string
		failures            int
		expectedTransitions []string
	}{
		{
			name:                "should open on the 3rd consecutive failure when the threshold is 3",
			failures:            3,
			expectedTransitions: []string{"CLOSED>OPEN"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, tr := newTestBreaker(tc.failures, 10*time.Second)

			for i := 0; i < tc.failures-1; i++ {
				_ = b.Do(context.Background(), fail)
			}
			assert.Equal(t, Closed, b.Status().State, "should still be closed before the last failure")
			_ = b.Do(context.Background(), fail)

			assert.Equal(t, Open, b.Status().State)
			assert.Equal(t, tc.expectedTransitions, *tr)
		})
	}
}

// Caso CB-E02 · existente · técnica: PE/TE · condición: los fallos deben ser consecutivos
func TestCBE02_UnExitoReiniciaElContadorDeFallos(t *testing.T) {
	testCases := []struct {
		name          string
		calls         []func(context.Context) error
		expectedState State
	}{
		{
			name:          "should stay closed when a success interrupts the failures",
			calls:         []func(context.Context) error{fail, fail, ok, fail, fail},
			expectedState: Closed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := newTestBreaker(3, time.Second)

			for _, call := range tc.calls {
				_ = b.Do(context.Background(), call)
			}

			assert.Equal(t, tc.expectedState, b.Status().State, "failures must be consecutive to open the circuit")
		})
	}
}

// Caso CB-E03 · existente · técnica: TE · condición: OPEN → CIRCUIT_OPEN sin invocar fn
func TestCBE03_AbiertoRechazaSinLlamarALaDependencia(t *testing.T) {
	testCases := []struct {
		name          string
		openFor       time.Duration
		expectedCause string
		expectedCalls int32
	}{
		{
			name:          "should reject with CIRCUIT_OPEN without calling the dependency when the circuit is open",
			openFor:       10 * time.Second,
			expectedCause: CauseCircuitOpen,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := newTestBreaker(1, tc.openFor)
			_ = b.Do(context.Background(), fail)
			var calls atomic.Int32

			err := b.Do(context.Background(), func(context.Context) error { calls.Add(1); return nil })

			var ue *UnavailableError
			require.ErrorAs(t, err, &ue)
			assert.Equal(t, tc.expectedCause, ue.Cause)
			assert.ErrorIs(t, err, ErrUnavailable)
			assert.Equal(t, tc.expectedCalls, calls.Load(), "the dependency must not be called while the circuit is open")
			assert.Positive(t, ue.RetryAfter)
			assert.LessOrEqual(t, ue.RetryAfter, tc.openFor, "RetryAfter should be within the cool-down")
		})
	}
}

// Caso CB-E04 · existente · técnica: TE/EG · condición: TIMEOUT cuenta como fallo
// TEMPORIZADOR REAL ACOTADO: context.WithTimeout de 50 ms; estabilidad verificada con -race -count=20.
func TestCBE04_LlamadaColgadaSeCortaPorTimeoutYCuenta(t *testing.T) {
	testCases := []struct {
		name          string
		failures      int
		expectedCause string
		expectedState State
	}{
		{
			name:          "should cut a hung call with TIMEOUT and open the circuit when timeouts reach the threshold",
			failures:      2,
			expectedCause: CauseTimeout,
			expectedState: Open,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := newTestBreaker(tc.failures, time.Second)
			hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
			start := time.Now()

			err := b.Do(context.Background(), hang)

			var ue *UnavailableError
			require.ErrorAs(t, err, &ue)
			assert.Equal(t, tc.expectedCause, ue.Cause)
			assert.Less(t, time.Since(start), time.Second, "a hung dependency must not block past the call timeout")
			_ = b.Do(context.Background(), hang)
			assert.Equal(t, tc.expectedState, b.Status().State, "timeouts must open the circuit")
		})
	}
}

// Caso CB-E05 · existente · técnica: TE · condición: OPEN→HALF_OPEN→CLOSED
func TestCBE05_ProbeExitosoEnHalfOpenCierra(t *testing.T) {
	testCases := []struct {
		name                string
		expectedState       State
		expectedTransitions []string
	}{
		{
			name:                "should close the circuit when the probe succeeds in half-open",
			expectedState:       Closed,
			expectedTransitions: []string{"CLOSED>OPEN", "OPEN>HALF_OPEN", "HALF_OPEN>CLOSED"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, clk, tr := newTestBreaker(1, 10*time.Second)
			_ = b.Do(context.Background(), fail)
			clk.Advance(11 * time.Second)

			err := b.Do(context.Background(), ok)

			assert.NoError(t, err, "probe after cool-down should go through")
			assert.Equal(t, tc.expectedState, b.Status().State)
			assert.Equal(t, tc.expectedTransitions, *tr)
		})
	}
}

// Caso CB-E06 · existente · técnica: TE · condición: HALF_OPEN→OPEN con nuevo cool-down
func TestCBE06_ProbeFallidoReabreConNuevoEnfriamiento(t *testing.T) {
	testCases := []struct {
		name             string
		expectedState    State
		minimumRetryTime time.Duration
	}{
		{
			name:             "should re-open with a new cool-down when the probe fails",
			expectedState:    Open,
			minimumRetryTime: 9 * time.Second,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, clk, _ := newTestBreaker(1, 10*time.Second)
			_ = b.Do(context.Background(), fail)
			clk.Advance(11 * time.Second)

			_ = b.Do(context.Background(), fail) // the probe fails

			st := b.Status()
			assert.Equal(t, tc.expectedState, st.State)
			assert.GreaterOrEqual(t, st.RetryAfter, tc.minimumRetryTime, "a new cool-down must start")
		})
	}
}

// Caso CB-E07 · existente · técnica: TE/EG · condición: segunda llamada durante el probe es rechazada
func TestCBE07_SoloUnProbeALaVez(t *testing.T) {
	testCases := []struct {
		name               string
		expectedFinalState State
		expectedCalls      int32
	}{
		{
			name:               "should reject a second call and close afterwards when a probe is in flight",
			expectedFinalState: Closed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, clk, _ := newTestBreaker(1, time.Second)
			_ = b.Do(context.Background(), fail)
			clk.Advance(2 * time.Second)
			release := make(chan struct{})
			started := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = b.Do(context.Background(), func(context.Context) error { close(started); <-release; return nil })
			}()
			<-started // the probe is in flight
			var calls atomic.Int32

			err := b.Do(context.Background(), func(context.Context) error { calls.Add(1); return nil })

			assert.ErrorIs(t, err, ErrUnavailable)
			assert.Equal(t, tc.expectedCalls, calls.Load(), "a second call during the probe must be rejected")
			close(release)
			wg.Wait()
			assert.Equal(t, tc.expectedFinalState, b.Status().State, "probe success should close the circuit")
		})
	}
}

// Caso CB-E08 · existente · técnica: EG · condición: cancelación del cliente no cuenta
func TestCBE08_CancelacionDelClienteNoEsFalloDeLaDependencia(t *testing.T) {
	testCases := []struct {
		name             string
		expectedErr      error
		expectedState    State
		expectedFailures int
	}{
		{
			name:          "should return context.Canceled and not count a failure when the client hangs up",
			expectedErr:   context.Canceled,
			expectedState: Closed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := newTestBreaker(1, time.Second)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			err := b.Do(ctx, func(c context.Context) error { <-c.Done(); return c.Err() })

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Equal(t, tc.expectedState, b.Status().State)
			assert.Equal(t, tc.expectedFailures, b.Status().Failures, "a client hang-up must not count against the dependency")
		})
	}
}

// Caso CB-E09 · existente · técnica: EG · condición: 200 llamadas rechazadas sin tocar la dependencia
// Usa una cota de tiempo real (40 ms) como oráculo de no-espera.
func TestCBE09_CircuitoAbiertoFallaRapidoBajoCarga(t *testing.T) {
	testCases := []struct {
		name          string
		concurrent    int
		maxDuration   time.Duration
		expectedCalls int32
	}{
		{
			name:        "should reject 200 concurrent calls within 40ms without touching the dependency when the circuit is open",
			concurrent:  200,
			maxDuration: 40 * time.Millisecond,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := newTestBreaker(1, time.Minute)
			_ = b.Do(context.Background(), fail)
			var calls atomic.Int32
			hang := func(ctx context.Context) error { calls.Add(1); <-ctx.Done(); return ctx.Err() }
			start := time.Now()
			var wg sync.WaitGroup

			for i := 0; i < tc.concurrent; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); _ = b.Do(context.Background(), hang) }()
			}
			wg.Wait()

			assert.Equal(t, tc.expectedCalls, calls.Load(), "calls reached a dependency behind an open circuit")
			assert.LessOrEqual(t, time.Since(start), tc.maxDuration, "rejected calls must not wait on the dependency")
		})
	}
}

// Caso CB-E10 · existente · técnica: TE · condición: Simulator DOWN → timeout → circuito abre → fallback PRE_AUTH
// TEMPORIZADOR REAL ACOTADO: CallTimeout de 30 ms; estabilidad verificada con -race -count=20.
func TestCBE10_SimuladorCaidoSeCortaPorTimeoutYAbreElCircuito(t *testing.T) {
	testCases := []struct {
		name             string
		failures         int
		expectedFallback string
	}{
		{
			name:             "should open the circuit with PRE_AUTH fallback when the simulator is down and calls time out",
			failures:         2,
			expectedFallback: "PRE_AUTH",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sim := &Simulator{}
			sys := New(sim, Config{Failures: tc.failures, OpenFor: time.Minute, CallTimeout: 30 * time.Millisecond}, nil)
			_, err := sys.Issue(context.Background())
			require.NoError(t, err, "UP should issue a code")
			sim.SetMode(ModeDown)

			for i := 0; i < tc.failures; i++ {
				start := time.Now()
				_, err := sys.Issue(context.Background())
				assert.ErrorIs(t, err, ErrUnavailable, "DOWN should be unavailable")
				assert.Less(t, time.Since(start), 500*time.Millisecond, "DOWN must be cut by the call timeout")
			}

			assert.False(t, sys.Availability().Available)
			assert.Equal(t, tc.expectedFallback, sys.Availability().Fallback)
			start := time.Now()
			_, err = sys.Issue(context.Background())
			assert.ErrorIs(t, err, ErrUnavailable)
			assert.Less(t, time.Since(start), 10*time.Millisecond, "an open circuit must fail immediately")
			assert.ErrorIs(t, sys.Scan(context.Background()), ErrUnavailable, "Scan shares the same breaker")
		})
	}
}

// Caso CB-E11 · existente · técnica: TE · condición: Status reporta HALF_OPEN al vencer el cool-down
func TestCBE11_StatusInformaHalfOpenTrasElEnfriamiento(t *testing.T) {
	testCases := []struct {
		name string
	}{
		{name: "should report HALF_OPEN once the cool-down is over and close after a successful probe"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, clk, _ := newTestBreaker(1, 10*time.Second)
			_ = b.Do(context.Background(), fail)
			st := b.Status()
			assert.Equal(t, Open, st.State)
			assert.Positive(t, st.RetryAfter, "want OPEN with time left")

			clk.Advance(11 * time.Second)

			st = b.Status()
			assert.Equal(t, HalfOpen, st.State, "after the cool-down the status must invite a probe")
			assert.Zero(t, st.RetryAfter)
			assert.NoError(t, b.Do(context.Background(), ok))
			assert.Equal(t, Closed, b.Status().State, "probe should close the circuit")
		})
	}
}

// Caso CB-E12 · existente · técnica: TE · condición: Availability OPEN→HALF_OPEN→CLOSED
// REFACTORIZADO: sin time.Sleep; el cool-down avanza con el reloj falso (sys.breaker.now). Conserva un único CallTimeout real de 20 ms para colgar al Simulator DOWN.
func TestCBE12_DisponibilidadPublicaSeRecuperaTrasElEnfriamiento(t *testing.T) {
	testCases := []struct {
		name string
	}{
		{name: "should recover the public availability through HALF_OPEN to CLOSED when the cool-down passes and the probe works"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			sim := &Simulator{}
			sys := New(sim, Config{Failures: 1, OpenFor: 40 * time.Millisecond, CallTimeout: 20 * time.Millisecond}, nil)
			clk := &clock{t: time.Unix(1_700_000_000, 0)}
			sys.breaker.now = clk.Now
			sim.SetMode(ModeDown)
			_, _ = sys.Issue(context.Background())
			assert.False(t, sys.Availability().Available, "should be unavailable while open")

			sim.SetMode(ModeUp)
			clk.Advance(60 * time.Millisecond)

			a := sys.Availability()
			assert.True(t, a.Available, "clients must be told to retry once the cool-down is over")
			assert.Equal(t, "HALF_OPEN", a.State)
			_, err := sys.Issue(context.Background())
			assert.NoError(t, err, "the probe should succeed")
			a = sys.Availability()
			assert.True(t, a.Available)
			assert.Equal(t, "CLOSED", a.State, "should be CLOSED after a successful probe")
		})
	}
}

// ── bulkhead y callbacks ─────────────────────────────────────────────────────

// Caso CB-E13 · existente · técnica: PE/VL · condición: OVERLOADED no cuenta como fallo
func TestCBE13_MamparoRechazaExcesoSinContarFallo(t *testing.T) {
	testCases := []struct {
		name             string
		maxConcurrent    int
		expectedCause    string
		expectedState    State
		expectedFailures int
	}{
		{
			name:          "should reject with OVERLOADED without counting a failure when all slots are busy",
			maxConcurrent: 2,
			expectedCause: CauseOverloaded,
			expectedState: Closed,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBreaker(Config{Failures: 1, OpenFor: time.Minute, CallTimeout: time.Second, MaxConcurrent: tc.maxConcurrent}, nil)
			release := make(chan struct{})
			started := make(chan struct{}, tc.maxConcurrent)
			var wg sync.WaitGroup
			for i := 0; i < tc.maxConcurrent; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_ = b.Do(context.Background(), func(context.Context) error { started <- struct{}{}; <-release; return nil })
				}()
			}
			for i := 0; i < tc.maxConcurrent; i++ {
				<-started // los cupos están ocupados
			}
			var calls atomic.Int32
			start := time.Now()

			err := b.Do(context.Background(), func(context.Context) error { calls.Add(1); return nil })

			var ue *UnavailableError
			require.ErrorAs(t, err, &ue)
			assert.Equal(t, tc.expectedCause, ue.Cause)
			assert.Zero(t, calls.Load(), "an overloaded call must not reach the dependency")
			assert.Less(t, time.Since(start), 50*time.Millisecond, "an overloaded call must be rejected immediately")
			st := b.Status()
			assert.Equal(t, tc.expectedState, st.State, "being overloaded is not the dependency's failure")
			assert.Equal(t, tc.expectedFailures, st.Failures)
			close(release)
			wg.Wait()
			assert.NoError(t, b.Do(context.Background(), ok), "slots must be freed once the calls finish")
		})
	}
}

// Caso CB-E14 · existente · técnica: EG · condición: callback reentrante no se bloquea
// TEMPORIZADOR REAL ACOTADO: CallTimeout de 50 ms y cota de 2 s; estabilidad verificada con -race -count=20.
func TestCBE14_OnChangeSeEjecutaFueraDelCerrojo(t *testing.T) {
	testCases := []struct {
		name    string
		timeout time.Duration
	}{
		{name: "should not deadlock when the onChange callback re-enters the breaker", timeout: 2 * time.Second},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var b *Breaker
			done := make(chan struct{})
			b = NewBreaker(Config{Failures: 1, OpenFor: time.Minute, CallTimeout: 50 * time.Millisecond}, func(from, to State) {
				_ = b.Status() // re-entrante: con el lock tomado esto se quedaría colgado para siempre
				close(done)
			})

			go func() { _ = b.Do(context.Background(), fail) }()

			select {
			case <-done:
			case <-time.After(tc.timeout):
				assert.Fail(t, "onChange deadlocked: callbacks must run after the lock is released")
			}
		})
	}
}

// Caso CB-E01..E15 · los 15 existentes
// Técnica: Transición de estados, Partición en clases de equivalencia, Adivinación de errores.
// Debe hacer / esperado: sin cambio de lógica (CB-E12 refactorizado, ver abajo)
// TEMPORIZADOR REAL ACOTADO: CallTimeout de 20 ms; estabilidad verificada con -race -count=20.
func TestCBE15_ContadorInflightNuncaSeFuga(t *testing.T) {
	testCases := []struct {
		name             string
		calls            int
		maxConcurrent    int
		expectedInflight int
	}{
		{
			name:          "should leave the in-flight counter at zero when mixed successes, failures and timeouts finish",
			calls:         100,
			maxConcurrent: 3,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBreaker(Config{Failures: 1000, OpenFor: time.Minute, CallTimeout: 20 * time.Millisecond, MaxConcurrent: tc.maxConcurrent}, nil)
			var wg sync.WaitGroup

			for i := 0; i < tc.calls; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					switch i % 3 {
					case 0:
						_ = b.Do(context.Background(), ok)
					case 1:
						_ = b.Do(context.Background(), fail)
					default:
						_ = b.Do(context.Background(), func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
					}
				}(i)
			}
			wg.Wait()

			b.mu.Lock()
			left := b.inflight
			b.mu.Unlock()
			assert.Equal(t, tc.expectedInflight, left, "in-flight counter leaked")
		})
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestBreaker(failures int, openFor time.Duration) (*Breaker, *clock, *[]string) {
	clk := &clock{t: time.Unix(1_700_000_000, 0)}
	var transitions []string
	b := NewBreaker(Config{Failures: failures, OpenFor: openFor, CallTimeout: 50 * time.Millisecond},
		func(from, to State) { transitions = append(transitions, from.String()+">"+to.String()) })
	b.now = clk.Now
	return b, clk, &transitions
}

var errBoom = errors.New("boom")

func fail(context.Context) error { return errBoom }
func ok(context.Context) error   { return nil }
