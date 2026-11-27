// Package testutil agrupa utilidades de prueba reutilizables entre paquetes.
package testutil

// Ptr devuelve un puntero al valor dado.
func Ptr[T any](v T) *T { return &v }
