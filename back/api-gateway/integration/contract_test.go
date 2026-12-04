//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"superapp/api-gateway/internal/membership"
)

// Contrato C4 (consulta del rol) verificado por ambos lados, cada uno sin el otro:
//
//	consumidor (api-gateway): su resolver de membresías contra un stub leído
//	del contrato, así el stub no puede alejarse de lo que verifica el proveedor;
//	proveedor (control-de-accesos): cada interacción se reproduce contra el
//	servicio real con los datos demo.
type contract struct {
	Consumer     string        `json:"consumer"`
	Provider     string        `json:"provider"`
	Interactions []interaction `json:"interactions"`
}

type interaction struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Request     struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
	} `json:"request"`
	Response struct {
		Status int `json:"status"`
		Body   any `json:"body"`
	} `json:"response"`
	Rules map[string]string `json:"rules"`
}

func loadContract(t *testing.T) contract {
	t.Helper()
	path := os.Getenv("CONTRACT")
	if path == "" {
		path = "../../../contracts/gateway-ca-role.json"
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	raw = []byte(strings.ReplaceAll(string(raw), "${INTERNAL_SECRET}", internalSecret))
	var c contract
	require.NoError(t, json.Unmarshal(raw, &c))
	return c
}

func TestS4_07(t *testing.T) {
	c := loadContract(t)

	t.Run("S4-07c consumidor: el resolver del gateway contra el stub del contrato", func(t *testing.T) {
		stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, it := range c.Interactions {
				want := it.Request.Headers["X-Internal-Secret"]
				if r.Method == it.Request.Method && r.URL.Path == it.Request.Path && r.Header.Get("X-Internal-Secret") == want {
					writeJSON(w, it.Response.Status, it.Response.Body)
					return
				}
			}
			t.Errorf("el gateway hizo una petición que no está en el contrato: %s %s", r.Method, r.URL.Path)
			writeJSON(w, http.StatusTeapot, map[string]any{"success": false})
		}))
		defer stub.Close()

		expected := map[string]struct {
			role   string
			member bool
			fails  bool
		}{
			"R1": {role: "RESIDENT", member: true},
			"R2": {member: false},
			"R3": {fails: true}, // 401 por secreto: debe verse como caída (503), nunca como "no miembro"
		}
		for _, it := range c.Interactions {
			exp, ok := expected[it.ID]
			require.True(t, ok, "interacción sin expectativa del consumidor: %s", it.ID)
			parts := strings.Split(strings.Trim(it.Request.Path, "/"), "/") // internal users {u} complexes {c} role
			require.Len(t, parts, 6, it.ID)
			resolver := membership.NewResolver(mustURL(t, stub.URL), it.Request.Headers["X-Internal-Secret"], time.Minute, nil)

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			role, member, err := resolver.Role(ctx, parts[2], parts[4])
			cancel()

			if exp.fails {
				require.ErrorIs(t, err, membership.ErrUnavailable, it.ID)
				continue
			}
			require.NoError(t, err, it.ID)
			require.Equal(t, exp.member, member, it.ID)
			require.Equal(t, exp.role, role, it.ID)
		}
	})

	t.Run("S4-07p proveedor: control-de-accesos real cumple cada interacción", func(t *testing.T) {
		for _, it := range c.Interactions {
			req, err := http.NewRequest(it.Request.Method, env.caDirect+it.Request.Path, nil)
			require.NoError(t, err)
			for k, v := range it.Request.Headers {
				req.Header.Set(k, v)
			}
			resp, err := client.Do(req)
			require.NoError(t, err, it.ID)
			var body any
			_ = json.NewDecoder(resp.Body).Decode(&body)
			resp.Body.Close()

			require.Equal(t, it.Response.Status, resp.StatusCode, "%s: %s", it.ID, it.Description)
			require.Empty(t, mismatches(it.Response.Body, body, it.Rules, "$"), "%s: %s", it.ID, it.Description)
		}
	})
}

// mismatches compara por tipo: el proveedor puede enviar más campos, nunca
// menos ni de otro tipo. Una regla restringe el valor de un campo.
func mismatches(expected, actual any, rules map[string]string, path string) []string {
	switch e := expected.(type) {
	case map[string]any:
		a, ok := actual.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: se esperaba un objeto, llegó %v", path, actual)}
		}
		var out []string
		for k, v := range e {
			got, ok := a[k]
			if !ok {
				out = append(out, path+"."+k+": falta")
				continue
			}
			out = append(out, mismatches(v, got, rules, path+"."+k)...)
			if rule, ok := rules[k]; ok && got != nil && !regexp.MustCompile("^(?:"+rule+")$").MatchString(fmt.Sprint(got)) {
				out = append(out, fmt.Sprintf("%s.%s: %v no cumple %s", path, k, got, rule))
			}
		}
		return out
	case []any:
		a, ok := actual.([]any)
		if !ok || len(a) != len(e) {
			return []string{fmt.Sprintf("%s: se esperaba una lista de %d, llegó %v", path, len(e), actual)}
		}
		var out []string
		for i := range e {
			out = append(out, mismatches(e[i], a[i], rules, fmt.Sprintf("%s[%d]", path, i))...)
		}
		return out
	default:
		if expected != nil && (actual == nil || reflect.TypeOf(expected) != reflect.TypeOf(actual)) {
			return []string{fmt.Sprintf("%s: se esperaba %T, llegó %v", path, expected, actual)}
		}
		return nil
	}
}
