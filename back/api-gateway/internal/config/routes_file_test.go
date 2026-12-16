package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T2 · GATEWAY_ROUTES_FILE: integrar un servicio es un cambio de configuración.
func TestLoadRoutes_T2(t *testing.T) {
	testCases := []struct {
		name        string
		file        string
		env         map[string]string
		expectedErr string
		expected    []string
	}{
		{
			name:     "should load a service with its secret and strip flag",
			file:     `{"services":[{"name":"paqueteria","prefix":"/api/v1/parcels/","url":"http://paqueteria:8084","secret_env":"PAQ_SECRET","strip":true}]}`,
			env:      map[string]string{"PAQ_SECRET": "s3"},
			expected: []string{"paqueteria /api/v1/parcels paqueteria:8084 s3 true"},
		},
		{
			name:     "should accept an empty list",
			file:     `{"services":[]}`,
			expected: nil,
		},
		{
			name:        "should refuse a prefix that takes over a built-in route",
			file:        `{"services":[{"name":"x","prefix":"/api/v1/access/extra","url":"http://x:1","secret_env":"S"}]}`,
			expectedErr: "overlaps the built-in route /api/v1/access",
		},
		{
			name:        "should refuse two services with overlapping prefixes",
			file:        `{"services":[{"name":"a","prefix":"/api/v1/parcels","url":"http://a:1","secret_env":"S"},{"name":"b","prefix":"/api/v1/parcels/x","url":"http://b:1","secret_env":"S"}]}`,
			expectedErr: "overlaps a",
		},
		{
			name:        "should refuse a prefix outside /api/v1",
			file:        `{"services":[{"name":"a","prefix":"/admin","url":"http://a:1","secret_env":"S"}]}`,
			expectedErr: "prefix must be a clean path under /api/v1/",
		},
		{
			name:        "should refuse a missing secret instead of forwarding without it",
			file:        `{"services":[{"name":"a","prefix":"/api/v1/parcels","url":"http://a:1","secret_env":"NOT_SET_P4"}]}`,
			expectedErr: "NOT_SET_P4 is required",
		},
		{
			name:        "should refuse a service without secret_env",
			file:        `{"services":[{"name":"a","prefix":"/api/v1/parcels","url":"http://a:1"}]}`,
			expectedErr: "secret_env is required",
		},
		{
			name:        "should refuse unknown fields (typos)",
			file:        `{"services":[{"name":"a","prefix":"/api/v1/parcels","url":"http://a:1","publik":true}]}`,
			expectedErr: "unknown field",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("S", "x")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			path := filepath.Join(t.TempDir(), "routes.json")
			require.NoError(t, os.WriteFile(path, []byte(tc.file), 0o600))

			routes, err := loadRoutes(path)

			if tc.expectedErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.expectedErr)
				return
			}
			require.NoError(t, err)
			var got []string
			for _, r := range routes {
				got = append(got, r.Name+" "+r.Prefix+" "+r.Upstream.URL.Host+" "+r.Upstream.Secret+" "+map[bool]string{true: "true", false: "false"}[r.Strip])
			}
			assert.Equal(t, tc.expected, got)
		})
	}
}
