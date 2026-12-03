package config

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_ServiceURLs_CF04(t *testing.T) {
	testCases := []struct {
		name        string
		key         string
		value       string
		expectedErr bool
	}{
		{
			name:        "should fail naming AUTH_URL when it is empty",
			key:         "AUTH_URL",
			value:       "",
			expectedErr: true,
		},
		{
			name:        "should fail naming AUTH_URL when it is relative",
			key:         "AUTH_URL",
			value:       "/auth",
			expectedErr: true,
		},
		{
			name:        "should fail naming AUTH_URL when it has no host",
			key:         "AUTH_URL",
			value:       "http://",
			expectedErr: true,
		},
		{
			name:        "should fail naming AUTH_URL when the scheme is ftp",
			key:         "AUTH_URL",
			value:       "ftp://auth:21",
			expectedErr: true,
		},
		{
			name:        "should fail naming AUTH_URL when it is malformed",
			key:         "AUTH_URL",
			value:       "http://[::1",
			expectedErr: true,
		},
		{
			name:        "should accept AUTH_URL when it is https",
			key:         "AUTH_URL",
			value:       "https://svc.internal:443/base",
			expectedErr: false,
		},
		{
			name:        "should fail naming CONTROL_ACCESOS_URL when it is empty",
			key:         "CONTROL_ACCESOS_URL",
			value:       "",
			expectedErr: true,
		},
		{
			name:        "should fail naming CONTROL_ACCESOS_URL when it is relative",
			key:         "CONTROL_ACCESOS_URL",
			value:       "/auth",
			expectedErr: true,
		},
		{
			name:        "should fail naming CONTROL_ACCESOS_URL when it has no host",
			key:         "CONTROL_ACCESOS_URL",
			value:       "http://",
			expectedErr: true,
		},
		{
			name:        "should fail naming CONTROL_ACCESOS_URL when the scheme is ftp",
			key:         "CONTROL_ACCESOS_URL",
			value:       "ftp://auth:21",
			expectedErr: true,
		},
		{
			name:        "should fail naming CONTROL_ACCESOS_URL when it is malformed",
			key:         "CONTROL_ACCESOS_URL",
			value:       "http://[::1",
			expectedErr: true,
		},
		{
			name:        "should accept CONTROL_ACCESOS_URL when it is https",
			key:         "CONTROL_ACCESOS_URL",
			value:       "https://svc.internal:443/base",
			expectedErr: false,
		},
		{
			name:        "should fail naming NOTIFICACIONES_URL when it is empty",
			key:         "NOTIFICACIONES_URL",
			value:       "",
			expectedErr: true,
		},
		{
			name:        "should fail naming NOTIFICACIONES_URL when it is relative",
			key:         "NOTIFICACIONES_URL",
			value:       "/auth",
			expectedErr: true,
		},
		{
			name:        "should fail naming NOTIFICACIONES_URL when it has no host",
			key:         "NOTIFICACIONES_URL",
			value:       "http://",
			expectedErr: true,
		},
		{
			name:        "should fail naming NOTIFICACIONES_URL when the scheme is ftp",
			key:         "NOTIFICACIONES_URL",
			value:       "ftp://auth:21",
			expectedErr: true,
		},
		{
			name:        "should fail naming NOTIFICACIONES_URL when it is malformed",
			key:         "NOTIFICACIONES_URL",
			value:       "http://[::1",
			expectedErr: true,
		},
		{
			name:        "should accept NOTIFICACIONES_URL when it is https",
			key:         "NOTIFICACIONES_URL",
			value:       "https://svc.internal:443/base",
			expectedErr: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv(tc.key, tc.value)

			_, err := Load()

			if tc.expectedErr {
				assert.ErrorContains(t, err, tc.key)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestLoad_TenantSecret_CF05(t *testing.T) {
	testCases := []struct {
		name        string
		secret      string
		expectedErr bool
	}{
		{
			name:        "should accept an empty secret when no tenant is sent",
			secret:      "",
			expectedErr: false,
		},
		{
			name:        "should fail when the secret has 31 bytes",
			secret:      strings.Repeat("k", 31),
			expectedErr: true,
		},
		{
			name:        "should accept the secret when it has 32 bytes",
			secret:      strings.Repeat("k", 32),
			expectedErr: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("AUTH_TENANT_HMAC_SECRET", tc.secret)

			_, err := Load()

			assert.Equal(t, tc.expectedErr, err != nil, "err = %v", err)
		})
	}
}

func TestLoad_NumericValues_CF06(t *testing.T) {
	keys := []string{"RATE_LIMIT_PUBLIC_PER_MIN", "RATE_LIMIT_USER_PER_MIN", "MAX_BODY_BYTES", "UPSTREAM_TIMEOUT_SECONDS", "ROLE_CACHE_TTL_SECONDS"}
	testCases := []struct {
		name        string
		value       string
		expectedErr bool
	}{
		{
			name:        "should fail when the value is 0",
			value:       "0",
			expectedErr: true,
		},
		{
			name:        "should fail when the value is negative",
			value:       "-1",
			expectedErr: true,
		},
		{
			name:        "should fail when the value is not numeric",
			value:       "abc",
			expectedErr: true,
		},
		{
			name:        "should accept the value when it is 1",
			value:       "1",
			expectedErr: false,
		},
	}

	for _, key := range keys {
		for _, tc := range testCases {
			t.Run(key+": "+tc.name, func(t *testing.T) {
				setRequiredEnv(t)
				t.Setenv(key, tc.value)

				_, err := Load()

				assert.Equal(t, tc.expectedErr, err != nil, "err = %v", err)
			})
		}
	}
}

func TestLoad_DefaultsAndExplicitValues_CF07(t *testing.T) {
	testCases := []struct {
		name             string
		env              map[string]string
		expectedResponse Config
	}{
		{
			name: "should use the documented defaults when only the required variables are set",
			expectedResponse: Config{
				Port:             "8080",
				AuthAudience:     "superapp-api",
				PublicRatePerMin: 10,
				MaxBodyBytes:     1 << 20,
				UpstreamTimeout:  30 * time.Second,
				RoleCacheTTL:     time.Minute,
			},
		},
		{
			name: "should respect the explicit values when every option is set",
			env: map[string]string{
				"ENV":                      "development",
				"PORT":                     "9000",
				"AUTH_JWKS_URL":            "http://keys/jwks",
				"CORS_ALLOWED_ORIGINS":     " http://a.example/ , ,http://b.example",
				"TRUST_FORWARDED_FOR":      "true",
				"EXPOSE_DEV_ROUTES":        "1",
				"UPSTREAM_TIMEOUT_SECONDS": "5",
			},
			expectedResponse: Config{
				Env:                "development",
				Port:               "9000",
				AuthJWKSURL:        "http://keys/jwks",
				CORSAllowedOrigins: []string{"http://a.example", "http://b.example"},
				TrustForwardedFor:  true,
				ExposeDevRoutes:    true,
				UpstreamTimeout:    5 * time.Second,
			},
		},
		{
			name: "should treat an invalid boolean as false when TRUST_FORWARDED_FOR is not a boolean",
			env:  map[string]string{"TRUST_FORWARDED_FOR": "si"},
			expectedResponse: Config{
				TrustForwardedFor: false,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}

			c, err := Load()

			require.NoError(t, err)
			expected := tc.expectedResponse
			assert.Equal(t, expected.TrustForwardedFor, c.TrustForwardedFor)
			if expected.Port == "" {
				return
			}
			assert.Equal(t, expected.Port, c.Port)
			assert.Equal(t, expected.UpstreamTimeout, c.UpstreamTimeout)
			assert.Equal(t, expected.ExposeDevRoutes, c.ExposeDevRoutes)
			assert.Equal(t, expected.Env == "development", c.IsDevelopment())
			if expected.AuthAudience != "" {
				assert.Equal(t, expected.AuthAudience, c.AuthAudience)
				assert.Equal(t, expected.PublicRatePerMin, c.PublicRatePerMin)
				assert.Equal(t, expected.MaxBodyBytes, c.MaxBodyBytes)
				assert.Equal(t, expected.RoleCacheTTL, c.RoleCacheTTL)
				assert.Empty(t, c.CORSAllowedOrigins)
				assert.Equal(t, "a", c.ControlDeAccesos.Secret)
				assert.Empty(t, c.Auth.Secret)
				return
			}
			assert.Equal(t, expected.AuthJWKSURL, c.AuthJWKSURL)
			assert.Equal(t, expected.CORSAllowedOrigins, c.CORSAllowedOrigins)
		})
	}
}

func TestLoad_Environment_CF08(t *testing.T) {
	testCases := []struct {
		name string
		env  string

		expectedErr string
	}{
		{
			name:        "should reject DEV_HS256_SECRET when ENV is staging",
			env:         "staging",
			expectedErr: "ENV=development",
		},
		{
			name:        "should reject DEV_HS256_SECRET when ENV is Development with a capital",
			env:         "Development",
			expectedErr: "ENV=development",
		},
		{
			name:        "should reject DEV_HS256_SECRET when ENV is dev",
			env:         "dev",
			expectedErr: "ENV=development",
		},
		{
			name:        "should reject DEV_HS256_SECRET when ENV is prod",
			env:         "prod",
			expectedErr: "ENV=development",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("ENV", tc.env)
			t.Setenv("DEV_HS256_SECRET", "x")

			_, err := Load()

			assert.ErrorContains(t, err, tc.expectedErr)
		})
	}
}

func TestLoad_AllErrors_CF09(t *testing.T) {
	testCases := []struct {
		name         string
		emptyKeys    []string
		expectedKeys []string
	}{
		{
			name:         "should report every missing variable in a single error when the environment is empty",
			emptyKeys:    []string{"AUTH_URL", "CONTROL_ACCESOS_URL", "NOTIFICACIONES_URL", "AUTH_JWT_ISSUER", "INTERNAL_SECRET"},
			expectedKeys: []string{"AUTH_URL", "CONTROL_ACCESOS_URL", "NOTIFICACIONES_URL", "AUTH_JWT_ISSUER", "INTERNAL_SECRET"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range tc.emptyKeys {
				t.Setenv(key, "")
			}

			_, err := Load()

			require.Error(t, err)
			for _, key := range tc.expectedKeys {
				assert.ErrorContains(t, err, key)
			}
		})
	}
}
