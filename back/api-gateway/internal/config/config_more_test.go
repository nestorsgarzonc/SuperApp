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
			name:  "should accept AUTH_URL when it is https",
			key:   "AUTH_URL",
			value: "https://svc.internal:443/base",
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
			name:  "should accept CONTROL_ACCESOS_URL when it is https",
			key:   "CONTROL_ACCESOS_URL",
			value: "https://svc.internal:443/base",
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
			name:  "should accept NOTIFICACIONES_URL when it is https",
			key:   "NOTIFICACIONES_URL",
			value: "https://svc.internal:443/base",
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
			name:   "should accept an empty secret when no tenant is sent",
			secret: "",
		},
		{
			name:        "should fail when the secret has 31 bytes",
			secret:      strings.Repeat("k", 31),
			expectedErr: true,
		},
		{
			name:   "should accept the secret when it has 32 bytes",
			secret: strings.Repeat("k", 32),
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
			name:  "should accept the value when it is 1",
			value: "1",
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
		name   string
		env    map[string]string
		assert func(t *testing.T, c Config)
	}{
		{
			name: "should use the documented defaults when only the required variables are set",
			assert: func(t *testing.T, c Config) {
				assert.Equal(t, "8080", c.Port)
				assert.Equal(t, "superapp-api", c.AuthAudience)
				assert.Equal(t, 10, c.PublicRatePerMin)
				assert.EqualValues(t, 1<<20, c.MaxBodyBytes)
				assert.Equal(t, 30*time.Second, c.UpstreamTimeout)
				assert.Equal(t, time.Minute, c.RoleCacheTTL)
				assert.False(t, c.TrustForwardedFor)
				assert.False(t, c.ExposeDevRoutes)
				assert.False(t, c.IsDevelopment())
				assert.Empty(t, c.CORSAllowedOrigins)
				assert.Equal(t, "a", c.ControlDeAccesos.Secret)
				assert.Empty(t, c.Auth.Secret)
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
			assert: func(t *testing.T, c Config) {
				assert.Equal(t, "9000", c.Port)
				assert.Equal(t, "http://keys/jwks", c.AuthJWKSURL)
				assert.Equal(t, []string{"http://a.example", "http://b.example"}, c.CORSAllowedOrigins)
				assert.True(t, c.TrustForwardedFor)
				assert.True(t, c.ExposeDevRoutes)
				assert.Equal(t, 5*time.Second, c.UpstreamTimeout)
				assert.True(t, c.IsDevelopment())
			},
		},
		{
			name: "should treat an invalid boolean as false when TRUST_FORWARDED_FOR is not a boolean",
			env:  map[string]string{"TRUST_FORWARDED_FOR": "si"},
			assert: func(t *testing.T, c Config) {
				assert.False(t, c.TrustForwardedFor)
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
			tc.assert(t, c)
		})
	}
}

func TestLoad_Environment_CF08(t *testing.T) {
	testCases := []struct {
		name string
		env  string
	}{
		{
			name: "should reject DEV_HS256_SECRET when ENV is staging",
			env:  "staging",
		},
		{
			name: "should reject DEV_HS256_SECRET when ENV is Development with a capital",
			env:  "Development",
		},
		{
			name: "should reject DEV_HS256_SECRET when ENV is dev",
			env:  "dev",
		},
		{
			name: "should reject DEV_HS256_SECRET when ENV is prod",
			env:  "prod",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("ENV", tc.env)
			t.Setenv("DEV_HS256_SECRET", "x")

			_, err := Load()

			assert.Error(t, err)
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
