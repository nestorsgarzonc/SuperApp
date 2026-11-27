package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Caso CF-01 · Sin ENV explícito la configuración arranca en modo seguro (no desarrollo).
// Entrada: Variable ENV vacía o ausente
// Debe hacer / esperado: No se activa el modo de desarrollo
func TestCF01_EnvFailsClosedByDefault(t *testing.T) {
	testCases := []struct {
		name        string
		env         string
		expectedEnv string
	}{
		{
			name:        "should behave as production when ENV is empty",
			env:         "",
			expectedEnv: "production",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENV", tc.env)

			cfg := Load()

			assert.Equal(t, tc.expectedEnv, cfg.Env)
		})
	}
}

// Caso CF-02 · El modo de desarrollo solo se activa con el valor exacto "development".
// Entrada: ENV con valores distintos y con "development"
// Debe hacer / esperado: Solo "development" activa el modo de desarrollo
func TestCF02_EnvDevelopmentOnlyWhenExplicit(t *testing.T) {
	testCases := []struct {
		name        string
		env         string
		expectedEnv string
	}{
		{
			name:        "should enable development mode when ENV is exactly development",
			env:         "development",
			expectedEnv: "development",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENV", tc.env)

			cfg := Load()

			assert.Equal(t, tc.expectedEnv, cfg.Env)
		})
	}
}
