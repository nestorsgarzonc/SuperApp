// Package fake contiene implementaciones funcionales simplificadas (FAKEs).
package fake

import (
	"context"
	"sync"
)

// Revocations es un FAKE en memoria del almacén de sesiones revocadas.
// Err simula una caída del almacén.
type Revocations struct {
	mu       sync.Mutex
	Sessions map[string]bool
	Err      error
}

// NewRevocations crea un almacén sin sesiones revocadas.
func NewRevocations() *Revocations { return &Revocations{Sessions: map[string]bool{}} }

// Revoked indica si la sesión fue revocada.
func (f *Revocations) Revoked(_ context.Context, sid string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Sessions[sid], f.Err
}
