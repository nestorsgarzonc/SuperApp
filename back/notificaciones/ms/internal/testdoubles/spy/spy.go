// Package spy contiene dobles que registran cómo se les usó (SPYs).
package spy

import (
	"context"
	"sync"

	"github.com/google/uuid"

	"superapp/notificaciones/internal/platform/push"
)

// Tokens es un SPY del almacén de tokens: devuelve ByUser y registra los borrados.
type Tokens struct {
	mu      sync.Mutex
	ByUser  map[uuid.UUID][]string
	Deleted []string
}

func (f *Tokens) TokensByUserIDs(context.Context, []uuid.UUID) (map[uuid.UUID][]string, error) {
	return f.ByUser, nil
}

func (f *Tokens) DeleteTokens(_ context.Context, tokens []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Deleted = append(f.Deleted, tokens...)
	return nil
}

// Pusher es un SPY del envío de push: registra los mensajes y responde con Result.
type Pusher struct {
	mu     sync.Mutex
	Sent   []push.Message
	Result func(push.Message) (push.Result, error)
}

func (f *Pusher) Send(_ context.Context, msg push.Message) (push.Result, error) {
	f.mu.Lock()
	f.Sent = append(f.Sent, msg)
	f.mu.Unlock()
	if f.Result != nil {
		return f.Result(msg)
	}
	return push.Result{}, nil
}
