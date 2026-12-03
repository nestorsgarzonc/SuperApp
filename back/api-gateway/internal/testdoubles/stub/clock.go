// Package stub contiene dobles con respuestas fijas o programadas (STUBs).
package stub

import (
	"sync"
	"time"
)

// Clock es un reloj ajustable a mano, seguro ante concurrencia.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock crea un reloj detenido en t.
func NewClock(t time.Time) *Clock { return &Clock{t: t} }

// Now devuelve el instante actual del reloj.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Set mueve el reloj al instante t.
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// Add avanza el reloj d.
func (c *Clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}
