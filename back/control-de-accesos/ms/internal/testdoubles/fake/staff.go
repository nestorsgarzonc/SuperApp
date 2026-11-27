// Package fake contiene implementaciones funcionales simplificadas (FAKEs).
package fake

import (
	"context"

	"github.com/google/uuid"
)

// Staff decide según un mapa "userID|complexID|role".
type Staff struct {
	Members map[string]bool
	Err     error
}

func (f Staff) IsStaffOfComplex(_ context.Context, u, c uuid.UUID, role string) (bool, error) {
	return f.Members[u.String()+"|"+c.String()+"|"+role], f.Err
}
