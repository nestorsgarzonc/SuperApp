// Package stub contiene dobles con respuestas fijas o programadas (STUBs).
package stub

import (
	"context"

	"github.com/google/uuid"
)

// MutedChecker responde que un usuario está silenciado según el mapa.
type MutedChecker map[uuid.UUID]bool

func (m MutedChecker) FilterRecipients(_ context.Context, userIDs []uuid.UUID, _ string) []uuid.UUID {
	out := []uuid.UUID{}
	for _, id := range userIDs {
		if !m[id] {
			out = append(out, id)
		}
	}
	return out
}
