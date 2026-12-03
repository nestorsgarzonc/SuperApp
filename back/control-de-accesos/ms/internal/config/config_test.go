package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoad_CF01(t *testing.T) {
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

func TestLoad_CF02(t *testing.T) {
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
