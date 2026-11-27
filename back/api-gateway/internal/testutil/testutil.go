// Package testutil agrupa utilidades de prueba reutilizables entre paquetes.
package testutil

import "net/url"

// MustParseURL parsea raw o entra en pánico (solo para pruebas).
func MustParseURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	return u
}
