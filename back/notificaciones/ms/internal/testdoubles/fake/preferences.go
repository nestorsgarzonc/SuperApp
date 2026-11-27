// Package fake contiene implementaciones funcionales simplificadas (FAKEs).
package fake

import (
	"context"

	"github.com/google/uuid"
)

// PreferencesRepo es un FAKE en memoria del repositorio de preferencias.
// Err fuerza un error; Queries cuenta las consultas a MutedUsers.
type PreferencesRepo struct {
	Rows    map[uuid.UUID]map[string]bool
	Err     error
	Queries int
}

// NewPreferencesRepo crea un repositorio vacío.
func NewPreferencesRepo() *PreferencesRepo {
	return &PreferencesRepo{Rows: map[uuid.UUID]map[string]bool{}}
}

// Set guarda directamente una preferencia.
func (m *PreferencesRepo) Set(userID uuid.UUID, group string, enabled bool) {
	if m.Rows[userID] == nil {
		m.Rows[userID] = map[string]bool{}
	}
	m.Rows[userID][group] = enabled
}

func (m *PreferencesRepo) GetByUser(_ context.Context, userID uuid.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	for g, e := range m.Rows[userID] {
		out[g] = e
	}
	return out, m.Err
}

func (m *PreferencesRepo) MutedUsers(_ context.Context, userIDs []uuid.UUID, group string) (map[uuid.UUID]bool, error) {
	m.Queries++
	if m.Err != nil {
		return nil, m.Err
	}
	out := map[uuid.UUID]bool{}
	for _, id := range userIDs {
		if enabled, ok := m.Rows[id][group]; ok && !enabled {
			out[id] = true
		}
	}
	return out, nil
}

func (m *PreferencesRepo) Save(_ context.Context, userID uuid.UUID, enabled map[string]bool) error {
	for g, e := range enabled {
		m.Set(userID, g, e)
	}
	return m.Err
}
