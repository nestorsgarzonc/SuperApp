//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"

	"controldeaccesos/internal/notifier"
)

// S4-05: contrato de K4 verificado por ambos lados, cada uno por separado.
//
//	Consumidor (S4-05c): el cliente real de CA (internal/notifier) contra un
//	stub que responde lo que dice contracts/ca-notificaciones.json y comprueba
//	la forma de cada solicitud y la política de reintentos.
//	Proveedor (S4-05p): notificaciones real responde cada interacción.

type contract struct {
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    struct {
			Required   map[string]string `json:"required"`
			Categories []string          `json:"categories_from_ca"`
		} `json:"body"`
	} `json:"request"`
	Interactions []struct {
		ID      string `json:"id"`
		Request struct {
			Secret   bool           `json:"secret"`
			RepeatOf string         `json:"repeat_of"`
			Body     map[string]any `json:"body"`
		} `json:"request"`
		Response struct {
			Status int            `json:"status"`
			Body   map[string]any `json:"body"`
		} `json:"response"`
		ConsumerAttempts int  `json:"consumer_attempts"`
		SameEventID      bool `json:"consumer_same_event_id"`
	} `json:"interactions"`
}

func loadContract(t *testing.T) contract {
	t.Helper()
	p, _ := filepath.Abs("../../../../contracts/ca-notificaciones.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var c contract
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

type seen struct {
	method, path string
	header       http.Header
	body         map[string]any
}

func TestS4Contract(t *testing.T) {
	c := loadContract(t)

	t.Run("S4-05c_consumidor:_el_notifier_de_CA_contra_el_stub_del_contrato", func(t *testing.T) {
		for _, in := range c.Interactions {
			if in.Request.RepeatOf != "" {
				continue // N2 es responsabilidad del proveedor (idempotencia)
			}
			t.Run(in.ID, func(t *testing.T) {
				var mu sync.Mutex
				var got []seen
				stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					var body map[string]any
					_ = json.Unmarshal(raw, &body)
					mu.Lock()
					got = append(got, seen{r.Method, r.URL.Path, r.Header.Clone(), body})
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(in.Response.Status)
					_ = json.NewEncoder(w).Encode(in.Response.Body)
				}))
				defer stub.Close()

				secret := ""
				if in.Request.Secret {
					secret = "secreto-del-contrato"
				}
				cl := notifier.New(stub.URL, secret, slog.New(slog.NewTextHandler(io.Discard, nil)))
				cid := uuid.MustParse(losPinos)
				ev := notifier.Event{ComplexID: &cid, UserIDs: []uuid.UUID{uuid.MustParse(andresID)}, Category: notifier.CategoryAccess, Title: "Acceso autorizado", Body: "Prueba"}
				if cat, ok := in.Request.Body["category"].(string); ok && cat != "NO_EXISTE" {
					ev.Category = cat
				}
				cl.Notify(context.Background(), ev)
				_ = cl.Close()

				if len(got) != in.ConsumerAttempts {
					t.Fatalf("ante %d el consumidor hizo %d intentos; el contrato pide %d", in.Response.Status, len(got), in.ConsumerAttempts)
				}
				first := got[0].body["event_id"]
				for i, s := range got {
					if s.method != c.Request.Method || s.path != c.Request.Path {
						t.Errorf("intento %d: %s %s, el contrato pide %s %s", i+1, s.method, s.path, c.Request.Method, c.Request.Path)
					}
					if s.header.Get("Content-Type") != c.Request.Headers["Content-Type"] {
						t.Errorf("intento %d: Content-Type %q", i+1, s.header.Get("Content-Type"))
					}
					if in.Request.Secret && s.header.Get("X-Internal-Secret") != secret {
						t.Errorf("intento %d: falta X-Internal-Secret", i+1)
					}
					for name, typ := range c.Request.Body.Required {
						v, ok := s.body[name]
						if !ok {
							t.Errorf("intento %d: falta el campo requerido %q", i+1, name)
							continue
						}
						if !hasType(v, typ) {
							t.Errorf("intento %d: %s = %v no es %s", i+1, name, v, typ)
						}
					}
					if cat, _ := s.body["category"].(string); !contains(c.Request.Body.Categories, cat) {
						t.Errorf("intento %d: category %q no está en el contrato", i+1, cat)
					}
					if in.SameEventID && s.body["event_id"] != first {
						t.Errorf("intento %d: event_id cambió (%v → %v): el reintento debe ser idempotente", i+1, first, s.body["event_id"])
					}
				}
			})
		}
	})

	t.Run("S4-05p_proveedor:_notificaciones_real_cumple_cada_interacción", func(t *testing.T) {
		var lastEvent map[string]any
		for _, in := range c.Interactions {
			if in.Response.Status >= 500 {
				continue // N5 lo cubre S4-08 contra el proveedor real
			}
			t.Run(in.ID, func(t *testing.T) {
				ev := event(t, in.Request.Body)
				if in.Request.RepeatOf != "" {
					ev = lastEvent
				}
				secret := ""
				if in.Request.Secret {
					secret = internalSecret
				}
				r := postInternal(t, secret, ev)
				if r.Status != in.Response.Status {
					t.Fatalf("status %d, el contrato pide %d (%s)", r.Status, in.Response.Status, r.Raw)
				}
				if want := in.Response.Body["success"]; r.Body["success"] != want {
					t.Errorf("success = %v, el contrato pide %v", r.Body["success"], want)
				}
				if code, ok := field(in.Response.Body, "error", "code").(string); ok && field(r.Body, "error", "code") != code {
					t.Errorf("error.code = %v, el contrato pide %s", field(r.Body, "error", "code"), code)
				}
				if in.Response.Status == http.StatusAccepted && field(r.Body, "data", "event_id") != ev["event_id"] {
					t.Errorf("data.event_id = %v, se esperaba %v", field(r.Body, "data", "event_id"), ev["event_id"])
				}
				var stored int
				_ = env.notifDB.QueryRow(`SELECT count(*) FROM notifications WHERE source_event_id = $1`, ev["event_id"]).Scan(&stored)
				want := 0
				if in.Response.Status == http.StatusAccepted {
					want = 1
				}
				if stored != want {
					t.Errorf("la bandeja tiene %d avisos del evento; el contrato pide %d", stored, want)
				}
				lastEvent = ev
			})
		}
	})
}

func hasType(v any, typ string) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "uuid":
		s, ok := v.(string)
		return ok && uuid.Validate(s) == nil
	case "uuid|null":
		return v == nil || hasType(v, "uuid")
	case "uuid[]":
		arr, ok := v.([]any)
		if !ok || len(arr) == 0 {
			return false
		}
		for _, x := range arr {
			if !hasType(x, "uuid") {
				return false
			}
		}
		return true
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}
