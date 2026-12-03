// Package spy contiene dobles que registran cómo se les usó (SPYs).
package spy

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"testing"

	"controldeaccesos/internal/audit"

	"github.com/stretchr/testify/require"
)

// LogRecord es un registro capturado por Log.
type LogRecord struct {
	Level slog.Level
	Msg   string
	Attrs map[string]any
}

// Log es un SPY de slog.Handler: guarda nivel, mensaje y atributos de cada registro.
type Log struct {
	mu      sync.Mutex
	records []LogRecord
}

func (l *Log) Enabled(context.Context, slog.Level) bool { return true }

func (l *Log) Handle(_ context.Context, r slog.Record) error {
	rec := LogRecord{Level: r.Level, Msg: r.Message, Attrs: map[string]any{}}
	r.Attrs(func(a slog.Attr) bool { rec.Attrs[a.Key] = a.Value.Any(); return true })
	l.mu.Lock()
	l.records = append(l.records, rec)
	l.mu.Unlock()
	return nil
}

func (l *Log) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *Log) WithGroup(string) slog.Handler      { return l }

// All devuelve una copia de los registros capturados.
func (l *Log) All() []LogRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]LogRecord(nil), l.records...)
}

// Next es un SPY del handler siguiente: registra cuántas veces se invocó y
// el contexto con el que se invocó.
type Next struct {
	Calls int
	Ctx   context.Context
}

func (s *Next) ServeHTTP(_ http.ResponseWriter, r *http.Request) {
	s.Calls++
	s.Ctx = r.Context()
}

// Auditor es un SPY del Auditor: registra cada entrada; Err simula un fallo
// de escritura (best-effort).
type Auditor struct {
	mu      sync.Mutex
	entries []audit.Entry
	Err     error
}

func (a *Auditor) Write(_ context.Context, e audit.Entry) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return a.Err
}

// All devuelve una copia de las entradas registradas.
func (a *Auditor) All() []audit.Entry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]audit.Entry(nil), a.entries...)
}

// Only exige exactamente una entrada y la devuelve.
func (a *Auditor) Only(t *testing.T) audit.Entry {
	t.Helper()
	es := a.All()
	require.Len(t, es, 1, "se esperaba 1 entrada de auditoria")
	return es[0]
}
