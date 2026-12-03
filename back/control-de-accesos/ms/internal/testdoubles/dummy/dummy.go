// Package dummy contiene dobles que solo llenan una firma: nunca se verifican.
package dummy

import (
	"io"
	"log/slog"
)

// Logger descarta todo lo que se escribe.
func Logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
