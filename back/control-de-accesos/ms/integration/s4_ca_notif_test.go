//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// ─── Oráculos del lado de notificaciones ───────────────────────────────────

type inboxRow struct {
	UserID, ComplexID, Type, Title, Body, EventID, Source string
	Data                                                  map[string]any
}

// inbox lee la bandeja que notificaciones guardó para un pase (data.grant_id).
func inbox(t *testing.T, grantID, event string) []inboxRow {
	t.Helper()
	rows, err := env.notifDB.Query(`
		SELECT n.user_id::text, coalesce(n.complex_id::text, ''), n.type, n.title, n.body, n.data::text,
		       n.source_event_id, coalesce(p.source, '')
		  FROM notifications n
		  LEFT JOIN processed_events p ON p.event_id = n.source_event_id
		 WHERE n.data->>'grant_id' = $1 AND n.data->>'event' = $2
		 ORDER BY n.user_id`, grantID, event)
	if err != nil {
		t.Fatalf("bandeja de notificaciones: %v", err)
	}
	defer rows.Close()
	var out []inboxRow
	for rows.Next() {
		var r inboxRow
		var data string
		if err := rows.Scan(&r.UserID, &r.ComplexID, &r.Type, &r.Title, &r.Body, &data, &r.EventID, &r.Source); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(data), &r.Data)
		out = append(out, r)
	}
	return out
}

// waitInbox espera hasta que la bandeja tenga n filas para el pase (o vence).
func waitInbox(t *testing.T, grantID, event string, n int, within time.Duration) []inboxRow {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		got := inbox(t, grantID, event)
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func countEvents(t *testing.T, eventIDs ...string) int {
	t.Helper()
	var n int
	if err := env.notifDB.QueryRow(`SELECT count(*) FROM processed_events WHERE event_id = ANY($1)`, pqArray(eventIDs)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func pqArray(s []string) string { return "{" + strings.Join(s, ",") + "}" }

// ─── Driver: CA a través de las cabeceras del gateway ──────────────────────

type grant struct{ ID, QR string }

func createGrant(t *testing.T, caURL, visitor string) (grant, response) {
	t.Helper()
	r := call(t, http.MethodPost, caURL+"/api/v1/access-grants", map[string]any{
		"unit_id": unitA102, "method": "QR", "visitor_type": "VISITOR", "visitor_name": visitor,
		"valid_until": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339),
	}, asGateway(sofiaID, "RESIDENT"))
	if r.Status != http.StatusCreated {
		t.Fatalf("crear pase: %d %s", r.Status, r.Raw)
	}
	id, _ := field(r.Body, "data", "id").(string)
	qr, _ := field(r.Body, "data", "qr_code_hash").(string)
	return grant{ID: id, QR: qr}, r
}

func uniqueName(prefix string) string { return prefix + " " + uuid.NewString()[:8] }

// ─── S4-01 Conectividad ────────────────────────────────────────────────────

func TestS4(t *testing.T) {
	t.Run("S4-01_conectividad:_un_pase_creado_en_CA_llega_a_la_bandeja_de_notificaciones", func(t *testing.T) {
		g, _ := createGrant(t, env.ca.URL, uniqueName("Visita S4-01"))
		got := waitInbox(t, g.ID, "grant_created", 1, 5*time.Second)
		if len(got) != 1 {
			t.Fatalf("notificaciones debía guardar 1 aviso del pase %s; guardó %d", g.ID, len(got))
		}
		if got[0].Source != "control-de-accesos" {
			t.Fatalf("processed_events.source = %q, se esperaba control-de-accesos", got[0].Source)
		}
	})

	// ─── S4-02 Interfaz y datos del evento grant_created ──────────────────
	t.Run("S4-02_interfaz:_el_evento_cumple_el_contrato_y_excluye_al_actor", func(t *testing.T) {
		name := uniqueName("José Ñúñez")
		g, _ := createGrant(t, env.ca.URL, name)
		got := waitInbox(t, g.ID, "grant_created", 1, 5*time.Second)
		if len(got) != 1 {
			t.Fatalf("se esperaba 1 destinatario (Andrés); llegaron %d", len(got))
		}
		n := got[0]
		checks := []struct {
			what      string
			got, want any
		}{
			{"user_id (Sofía crea, solo Andrés recibe)", n.UserID, andresID},
			{"complex_id", n.ComplexID, losPinos},
			{"category", n.Type, "ACCESS"},
			{"title", n.Title, "Acceso autorizado"},
			{"body", n.Body, "Se autorizó el ingreso de " + name + " a A-102"},
			{"data.unit_id", n.Data["unit_id"], unitA102},
			{"data.method", n.Data["method"], "QR"},
		}
		for _, c := range checks {
			if c.got != c.want {
				t.Errorf("%s = %v, se esperaba %v", c.what, c.got, c.want)
			}
		}
		id, err := uuid.Parse(n.EventID)
		if err != nil || id.Version() != 7 {
			t.Errorf("event_id %q debía ser un UUID v7 (llave de idempotencia)", n.EventID)
		}
	})

	// ─── S4-03 Interfaz: validación en portería (evento VISITOR) ───────────
	t.Run("S4-03_interfaz:_el_guardia_valida_el_QR_y_los_dos_residentes_reciben_VISITOR", func(t *testing.T) {
		g, _ := createGrant(t, env.ca.URL, uniqueName("Visita S4-03"))
		r := call(t, http.MethodPost, env.ca.URL+"/api/v1/access-grants/validate",
			map[string]any{"complex_id": losPinos, "method": "QR", "qr_code": g.QR}, asGateway(luisID, "GUARD"))
		if r.Status != http.StatusOK || field(r.Body, "data", "valid") != true {
			t.Fatalf("validar QR: %d %s", r.Status, r.Raw)
		}
		got := waitInbox(t, g.ID, "grant_validated", 2, 5*time.Second)
		if len(got) != 2 {
			t.Fatalf("el ingreso debía avisar a Sofía y a Andrés; llegaron %d", len(got))
		}
		for _, n := range got {
			if n.Type != "VISITOR" || n.Title != "Visitante en portería" {
				t.Errorf("aviso para %s: category=%s title=%q", n.UserID, n.Type, n.Title)
			}
		}
		if got[0].EventID != got[1].EventID {
			t.Errorf("los dos destinatarios debían salir del mismo evento")
		}
	})

	// ─── S4-10 Interfaz, caso negativo: lo que no cambia un pase no avisa ──
	t.Run("S4-10_interfaz:_un_QR_inexistente_en_portería_no_envía_ningún_aviso", func(t *testing.T) {
		var before, after int
		if err := env.notifDB.QueryRow(`SELECT count(*) FROM processed_events`).Scan(&before); err != nil {
			t.Fatal(err)
		}
		r := call(t, http.MethodPost, env.ca.URL+"/api/v1/access-grants/validate",
			map[string]any{"complex_id": losPinos, "method": "QR", "qr_code": "SA-NO-EXISTE-" + uuid.NewString()[:8]}, asGateway(luisID, "GUARD"))
		if r.Status != http.StatusOK || field(r.Body, "data", "valid") != false {
			t.Fatalf("validar un QR inexistente: %d %s", r.Status, r.Raw)
		}
		time.Sleep(1500 * time.Millisecond) // el aviso, si saliera, va en segundo plano
		if err := env.notifDB.QueryRow(`SELECT count(*) FROM processed_events`).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if after != before {
			t.Fatalf("notificaciones recibió %d eventos; un rechazo en portería no debe avisar", after-before)
		}
	})

	// ─── S4-04 Valores límite del lado del proveedor ───────────────────────
	t.Run("S4-04a_límite:_title_de_200_se_conserva_y_de_201_se_recorta_a_200", func(t *testing.T) {
		for _, tc := range []struct {
			n, want int
		}{{200, 200}, {201, 200}} {
			ev := event(t, map[string]any{"title": strings.Repeat("t", tc.n)})
			r := postInternal(t, internalSecret, ev)
			if r.Status != http.StatusAccepted {
				t.Fatalf("title de %d: %d %s", tc.n, r.Status, r.Raw)
			}
			var title string
			if err := env.notifDB.QueryRow(`SELECT title FROM notifications WHERE source_event_id = $1`, ev["event_id"]).Scan(&title); err != nil {
				t.Fatal(err)
			}
			if len([]rune(title)) != tc.want {
				t.Errorf("title de %d caracteres quedó con %d; se esperaban %d", tc.n, len([]rune(title)), tc.want)
			}
		}
	})

	t.Run("S4-04b_límite:_5000_destinatarios_se_aceptan_y_5001_dan_422", func(t *testing.T) {
		for _, tc := range []struct {
			n    int
			want int
		}{{5000, http.StatusAccepted}, {5001, http.StatusUnprocessableEntity}} {
			ids := make([]string, tc.n)
			for i := range ids {
				ids[i] = uuid.NewString()
			}
			ev := event(t, map[string]any{"user_ids": ids})
			r := postInternal(t, internalSecret, ev)
			if r.Status != tc.want {
				t.Fatalf("%d destinatarios: %d, se esperaba %d (%s)", tc.n, r.Status, tc.want, r.Raw)
			}
			var stored int
			_ = env.notifDB.QueryRow(`SELECT count(*) FROM notifications WHERE source_event_id = $1`, ev["event_id"]).Scan(&stored)
			wantStored := map[int]int{5000: 5000, 5001: 0}[tc.n]
			if stored != wantStored {
				t.Errorf("%d destinatarios: %d filas en la bandeja, se esperaban %d", tc.n, stored, wantStored)
			}
		}
	})

	// ─── S4-06..S4-08 Inyección de fallas en K4 ────────────────────────────
	t.Run("S4-06_falla:_notificaciones_caída:_CA_responde_201_y_el_aviso_se_pierde", func(t *testing.T) {
		env.toxi.setEnabled(t, "notif", false)
		mark := env.ca.logs.Mark()
		g, r := createGrant(t, env.ca.URL, uniqueName("Visita S4-06"))
		if r.Elapsed > time.Second {
			t.Errorf("crear el pase tardó %s: la falla de notificaciones no debe bloquear a CA", r.Elapsed)
		}
		// 3 intentos: 0 s, +0,5 s, +1 s → el último error queda registrado antes de ~2 s.
		failed := waitLog(env.ca.logs, mark, 6*time.Second, "event delivery failed", "attempts=3")
		if len(failed) == 0 {
			t.Fatalf("CA debía reintentar 3 veces y registrar la falla; registro:\n%s", strings.Join(env.ca.logs.Since(mark, "notifier"), "\n"))
		}
		env.toxi.setEnabled(t, "notif", true)
		if got := waitInbox(t, g.ID, "grant_created", 1, 2*time.Second); len(got) != 0 {
			t.Fatalf("el aviso no debía llegar después de agotar los reintentos; llegaron %d", len(got))
		}
		if ok := call(t, http.MethodGet, env.ca.URL+"/api/v1/access-grants/"+g.ID, nil, asGateway(sofiaID, "RESIDENT")); ok.Status != http.StatusOK || field(ok.Body, "data", "status") != "ACTIVE" {
			t.Fatalf("el pase debía quedar ACTIVE: %d %s", ok.Status, ok.Raw)
		}
	})

	t.Run("S4-07_falla:_notificaciones_no_responde_a_tiempo:_reintentos_sin_duplicar_avisos", func(t *testing.T) {
		env.toxi.addLatency(t, "notif", 4000) // > 3 s del cliente de CA
		mark := env.ca.logs.Mark()
		g, r := createGrant(t, env.ca.URL, uniqueName("Visita S4-07"))
		if r.Elapsed > time.Second {
			t.Errorf("crear el pase tardó %s: la lentitud de notificaciones no debe bloquear a CA", r.Elapsed)
		}
		// 3 intentos de 3 s + esperas de 0,5 y 1 s ≈ 10,5 s.
		failed := waitLog(env.ca.logs, mark, 15*time.Second, "event delivery failed", "attempts=3")
		if len(failed) == 0 {
			t.Fatalf("CA debía agotar 3 intentos por timeout; registro:\n%s", strings.Join(env.ca.logs.Since(mark, "notifier"), "\n"))
		}
		got := waitInbox(t, g.ID, "grant_created", 1, 2*time.Second)
		if len(got) != 1 {
			t.Fatalf("notificaciones recibió los 3 intentos con el mismo event_id: debía guardar 1 aviso, guardó %d", len(got))
		}
		if n := countEvents(t, got[0].EventID); n != 1 {
			t.Fatalf("processed_events tiene %d filas para el evento, se esperaba 1", n)
		}
	})

	t.Run("S4-08_falla:_notificaciones_responde_500_y_el_reintento_entrega_el_aviso", func(t *testing.T) {
		env.toxi.setEnabled(t, "notifdb", false) // sin su BD, notificaciones responde 500 SYS_001
		mark := env.ca.logs.Mark()
		notifMark := env.notif.logs.Mark()
		g, r := createGrant(t, env.ca.URL, uniqueName("Visita S4-08"))
		if r.Status != http.StatusCreated || r.Elapsed > time.Second {
			t.Fatalf("CA debía responder 201 sin esperar: %d en %s", r.Status, r.Elapsed)
		}
		// Primer intento ≈ 0 s, segundo ≈ 0,5 s, tercero ≈ 1,5 s: se restaura entre el 2.º y el 3.º.
		time.Sleep(1000 * time.Millisecond)
		env.toxi.setEnabled(t, "notifdb", true)
		got := waitInbox(t, g.ID, "grant_created", 1, 6*time.Second)
		if len(got) != 1 {
			t.Fatalf("tras el 500 el reintento debía entregar 1 aviso; hay %d. CA:\n%s\nnotificaciones:\n%s", len(got),
				strings.Join(env.ca.logs.Since(mark, "notifier"), "\n"), strings.Join(env.notif.logs.Since(notifMark, "internal/notifications"), "\n"))
		}
		if errs := env.notif.logs.Since(notifMark, "internal error"); len(errs) == 0 {
			t.Errorf("notificaciones debía responder 500 al menos una vez antes del reintento exitoso")
		}
		if failed := env.ca.logs.Since(mark, "event delivery failed"); len(failed) != 0 {
			t.Errorf("CA no debía registrar la entrega como fallida: %v", failed)
		}
	})

	// ─── S4-09 Error: secreto interno distinto ─────────────────────────────
	t.Run("S4-09_error:_X-Internal-Secret_incorrecto:_401_sin_reintentos_y_el_pase_se_crea", func(t *testing.T) {
		bad, err := startCA(t.Context(), "ca-secreto-malo", randomSecret(16))
		if bad != nil && bad.c != nil {
			t.Cleanup(func() { terminate(bad.c) })
		}
		if err != nil {
			t.Fatalf("CA con otro secreto: %v", err)
		}
		mark := bad.logs.Mark()
		g, _ := createGrant(t, bad.URL, uniqueName("Visita S4-09"))
		failed := waitLog(bad.logs, mark, 5*time.Second, "event delivery failed")
		if len(failed) != 1 || !strings.Contains(failed[0], "attempts=1") || !strings.Contains(failed[0], "401") {
			t.Fatalf("CA debía registrar un solo intento rechazado con 401; registro: %v", failed)
		}
		if got := inbox(t, g.ID, "grant_created"); len(got) != 0 {
			t.Fatalf("notificaciones no debía guardar avisos sin el secreto; hay %d", len(got))
		}
	})
}

// ─── Utilidades ────────────────────────────────────────────────────────────

func waitLog(l *logSink, mark int, within time.Duration, subs ...string) []string {
	deadline := time.Now().Add(within)
	for {
		got := l.Since(mark, subs...)
		if len(got) > 0 || time.Now().After(deadline) {
			return got
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// event arma una solicitud válida de docs/events.md y aplica cambios.
func event(t *testing.T, override map[string]any) map[string]any {
	t.Helper()
	ev := map[string]any{
		"event_id": uuid.Must(uuid.NewV7()).String(), "source": "it-s4",
		"complex_id": losPinos, "user_ids": []string{andresID},
		"category": "ACCESS", "title": "Acceso autorizado", "body": "Prueba S4",
		"data": map[string]any{"event": "it"},
	}
	for k, v := range override {
		ev[k] = v
	}
	return ev
}

func postInternal(t *testing.T, secret string, body any) response {
	t.Helper()
	h := map[string]string{}
	if secret != "" {
		h["X-Internal-Secret"] = secret
	}
	return call(t, http.MethodPost, env.notif.URL+"/internal/notifications", body, h)
}
