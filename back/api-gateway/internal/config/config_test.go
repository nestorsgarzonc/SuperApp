package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_Defaults(t *testing.T) {
	testCases := []struct {
		name                string
		expectedEnv         string
		expectedAuthJWKSURL string
		expectedUserRate    int
	}{
		{
			name:                "should load production defaults when only required variables are set",
			expectedEnv:         "production",
			expectedAuthJWKSURL: "http://auth:8081/.well-known/jwks.json",
			expectedUserRate:    300,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)

			cfg, err := Load()

			require.NoError(t, err)
			assert.Equal(t, tc.expectedEnv, cfg.Env)
			assert.Equal(t, tc.expectedAuthJWKSURL, cfg.AuthJWKSURL)
			assert.Equal(t, tc.expectedUserRate, cfg.UserRatePerMin)
		})
	}
}

func TestLoad_DevSwitches(t *testing.T) {
	testCases := []struct {
		name        string
		key         string
		value       string
		env         string
		expectedErr string
	}{
		{
			name:        "should reject DEV_HS256_SECRET when env is not development",
			key:         "DEV_HS256_SECRET",
			value:       "x",
			expectedErr: "ENV=development",
		},
		{
			name:        "should reject EXPOSE_DEV_ROUTES when env is not development",
			key:         "EXPOSE_DEV_ROUTES",
			value:       "true",
			expectedErr: "ENV=development",
		},
		{
			name:        "should reject wildcard CORS_ALLOWED_ORIGINS when env is not development",
			key:         "CORS_ALLOWED_ORIGINS",
			value:       "*",
			expectedErr: "ENV=development",
		},
		{
			name:        "should accept DEV_HS256_SECRET when env is development",
			key:         "DEV_HS256_SECRET",
			value:       "x",
			env:         "development",
			expectedErr: "",
		},
		{
			name:        "should accept EXPOSE_DEV_ROUTES when env is development",
			key:         "EXPOSE_DEV_ROUTES",
			value:       "true",
			env:         "development",
			expectedErr: "",
		},
		{
			name:        "should accept wildcard CORS_ALLOWED_ORIGINS when env is development",
			key:         "CORS_ALLOWED_ORIGINS",
			value:       "*",
			env:         "development",
			expectedErr: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv(tc.key, tc.value)
			if tc.env != "" {
				t.Setenv("ENV", tc.env)
			}

			_, err := Load()

			if tc.expectedErr != "" {
				assert.ErrorContains(t, err, tc.expectedErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestLoad_Secrets(t *testing.T) {
	testCases := []struct {
		name        string
		overrides   map[string]string
		expectedErr []string
	}{
		{
			name: "should report every invalid secret when secrets are empty or too short",
			overrides: map[string]string{
				"NOTIFICACIONES_SECRET":   "",
				"INTERNAL_SECRET":         "",
				"AUTH_TENANT_HMAC_SECRET": "short",
			},
			expectedErr: []string{"NOTIFICACIONES_SECRET", "INTERNAL_SECRET", "AUTH_TENANT_HMAC_SECRET"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			for key, value := range tc.overrides {
				t.Setenv(key, value)
			}

			_, err := Load()

			require.Error(t, err)
			for _, want := range tc.expectedErr {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AUTH_URL", "http://auth:8081")
	t.Setenv("CONTROL_ACCESOS_URL", "http://ca:8080")
	t.Setenv("CONTROL_ACCESOS_SECRET", "a")
	t.Setenv("NOTIFICACIONES_URL", "http://notif:8083")
	t.Setenv("NOTIFICACIONES_SECRET", "b")
	t.Setenv("AUTH_JWT_ISSUER", "http://auth:8081")
	t.Setenv("INTERNAL_SECRET", "c")
}
