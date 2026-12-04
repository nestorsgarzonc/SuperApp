//go:build integration

// Package integration verifica a nivel de integración la sub-estructura
//
//	S4: control-de-accesos (CA) + notificaciones, conector K4
//	    POST /internal/notifications con X-Internal-Secret (docs/events.md)
//
// Las dos partes son reales: CA y notificaciones corren con su propio binario
// (compilado por scripts/test-integration-ca-notif.sh) dentro de contenedores,
// cada uno con su base de datos real en Postgres 18. Todo lo crea TestMain con
// Testcontainers en una red propia y en puertos que asigna el sistema
// operativo; al terminar se destruye.
//
// El gateway está fuera de la sub-estructura: la prueba hace de driver y llama
// a CA con las cabeceras de confianza que pondría el gateway (X-Gateway-Secret,
// X-User-ID, X-Complex-ID, X-Complex-Role).
//
//	prueba (driver) → CA → Toxiproxy "notif" (fallas en K4) → notificaciones → Toxiproxy "notifdb" → Postgres
//
// Oráculos: la bandeja y processed_events de la base de notificaciones (el otro
// lado del conector) y el registro de CA (lado del productor: intentos y error).
//
// Correr: bash scripts/test-integration-ca-notif.sh
package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/go-connections/nat"
	_ "github.com/lib/pq"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Datos demo de back/control-de-accesos/db/seeds/001_demo.sql. Solo se leen.
const (
	losPinos  = "00000000-0000-0000-0000-000000000001"
	unitA102  = "10000000-0000-0000-0000-000000000102" // residentes: Sofía y Andrés
	sofiaID   = "10000000-0000-0000-0000-000000000006" // residente de A-102 (crea los pases)
	andresID  = "10000000-0000-0000-0000-000000000007" // residente de A-102 (recibe el aviso)
	luisID    = "10000000-0000-0000-0000-000000000003" // guardia de Los Pinos
	caPort    = "8080/tcp"
	notifPort = "8083/tcp"
)

// Secretos de la corrida: al azar en cada ejecución, nunca en el código.
var (
	pgPassword      = randomSecret(12)
	caDBPassword    = randomSecret(12)
	notifDBPassword = randomSecret(12)
	internalSecret  = randomSecret(16)
	caGatewaySecret = randomSecret(16)
	notifGwSecret   = randomSecret(16)
	devJWTSecret    = randomSecret(16)
)

func randomSecret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

type environment struct {
	net      string
	postgres testcontainers.Container
	toxi     *toxiproxy

	ca      *service // CA real, apunta a notificaciones a través de Toxiproxy
	notif   *service // notificaciones real, su BD a través de Toxiproxy
	notifDB *sql.DB  // oráculo: base de notificaciones, conexión directa
}

type service struct {
	c    testcontainers.Container
	URL  string
	logs *logSink
}

var env environment

func TestMain(m *testing.M) {
	ctx := context.Background()
	cleanup, err := setup(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[integration] no se pudo crear el entorno:", err)
		cleanup()
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Binarios que compila el script (rutas absolutas en el host).
func binary(key string) (string, error) {
	p := os.Getenv(key)
	if p == "" {
		return "", fmt.Errorf("falta %s: corre la suite con bash scripts/test-integration-ca-notif.sh", key)
	}
	return filepath.Abs(p)
}

func setup(ctx context.Context) (func(), error) {
	var stops []func()
	cleanup := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	keep := func(c testcontainers.Container) { stops = append(stops, func() { terminate(c) }) }

	if _, err := binary("IT_CA_BIN"); err != nil {
		return cleanup, err
	}
	notifBin, err := binary("IT_NOTIF_BIN")
	if err != nil {
		return cleanup, err
	}
	toxiBin, err := binary("IT_TOXIPROXY_BIN")
	if err != nil {
		return cleanup, err
	}
	pgImage := getenv("IT_POSTGRES_IMAGE", "postgres:18-alpine")
	runtimeImage := getenv("IT_RUNTIME_IMAGE", pgImage) // cualquier Linux: los binarios son estáticos

	nw, err := network.New(ctx)
	if err != nil {
		return cleanup, fmt.Errorf("red: %w", err)
	}
	stops = append(stops, func() { _ = nw.Remove(context.Background()) })
	env.net = nw.Name

	// ─── Postgres: una base y un rol por servicio (como en docker-compose) ──
	initDB, err := filepath.Abs("../../../../infra/docker/postgres/init-databases.sh")
	if err != nil {
		return cleanup, err
	}
	pg, err := start(ctx, testcontainers.ContainerRequest{
		Image: pgImage,
		Env: map[string]string{
			"POSTGRES_USER": "postgres", "POSTGRES_PASSWORD": pgPassword,
			"AUTH_DB_PASSWORD": randomSecret(8), "CONTROL_ACCESOS_DB_PASSWORD": caDBPassword, "NOTIFICACIONES_DB_PASSWORD": notifDBPassword,
		},
		Files:          []testcontainers.ContainerFile{{HostFilePath: initDB, ContainerFilePath: "/docker-entrypoint-initdb.d/00-init-databases.sh", FileMode: 0o755}},
		ExposedPorts:   []string{"5432/tcp"},
		Networks:       []string{nw.Name},
		NetworkAliases: map[string][]string{nw.Name: {"postgres"}},
		WaitingFor:     wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(2 * time.Minute),
	})
	if pg != nil {
		keep(pg)
	}
	if err != nil {
		return cleanup, fmt.Errorf("postgres: %w", err)
	}
	env.postgres = pg

	// Esquemas reales: migraciones y seeds de CA, migración de notificaciones.
	caDir, _ := filepath.Abs("../../db")
	notifDir, _ := filepath.Abs("../../../notificaciones/db/migrations")
	if err := applySQL(ctx, pg, "control_de_accesos", caDBPassword, filepath.Join(caDir, "migrations"), filepath.Join(caDir, "seeds")); err != nil {
		return cleanup, fmt.Errorf("esquema de control-de-accesos: %w", err)
	}
	if err := applySQL(ctx, pg, "notificaciones", notifDBPassword, notifDir); err != nil {
		return cleanup, fmt.Errorf("esquema de notificaciones: %w", err)
	}

	pgHost, err := hostPort(ctx, pg, "5432/tcp")
	if err != nil {
		return cleanup, err
	}
	dsn := (&url.URL{Scheme: "postgres", User: url.UserPassword("notificaciones", notifDBPassword), Host: pgHost, Path: "/notificaciones", RawQuery: "sslmode=disable"}).String()
	if env.notifDB, err = sql.Open("postgres", dsn); err != nil {
		return cleanup, err
	}
	stops = append(stops, func() { _ = env.notifDB.Close() })

	// ─── Toxiproxy: K4 (CA → notificaciones) y la BD de notificaciones ──────
	tx, err := start(ctx, testcontainers.ContainerRequest{
		Image:          runtimeImage,
		Entrypoint:     []string{"/toxiproxy", "-host", "0.0.0.0", "-port", "8474"},
		Files:          []testcontainers.ContainerFile{{HostFilePath: toxiBin, ContainerFilePath: "/toxiproxy", FileMode: 0o755}},
		ExposedPorts:   []string{"8474/tcp"},
		Networks:       []string{nw.Name},
		NetworkAliases: map[string][]string{nw.Name: {"toxiproxy"}},
		WaitingFor:     wait.ForHTTP("/version").WithPort("8474/tcp").WithStartupTimeout(time.Minute),
	})
	if tx != nil {
		keep(tx)
	}
	if err != nil {
		return cleanup, fmt.Errorf("toxiproxy: %w", err)
	}
	api, err := hostPort(ctx, tx, "8474/tcp")
	if err != nil {
		return cleanup, err
	}
	env.toxi = &toxiproxy{api: "http://" + api, client: &http.Client{Timeout: 10 * time.Second}}
	for _, p := range []struct{ name, listen, upstream string }{
		{"notif", "0.0.0.0:8666", "notificaciones:8083"},
		{"notifdb", "0.0.0.0:8667", "postgres:5432"},
	} {
		if err := env.toxi.createProxy(p.name, p.listen, p.upstream); err != nil {
			return cleanup, fmt.Errorf("toxiproxy %s: %w", p.name, err)
		}
	}

	// ─── notificaciones real ───────────────────────────────────────────────
	notifDSN := (&url.URL{Scheme: "postgres", User: url.UserPassword("notificaciones", notifDBPassword), Host: "toxiproxy:8667", Path: "/notificaciones", RawQuery: "sslmode=disable"}).String()
	env.notif, err = startService(ctx, "notificaciones", runtimeImage, notifBin, notifPort, map[string]string{
		"ENV": "development", "PORT": "8083", "DATABASE_URL": notifDSN,
		"GATEWAY_SECRET": notifGwSecret, "INTERNAL_SECRET": internalSecret,
		"JWT_SECRET": devJWTSecret, "ALLOW_UNVERIFIED_BEARER": "false",
	})
	if env.notif != nil && env.notif.c != nil {
		keep(env.notif.c)
	}
	if err != nil {
		return cleanup, fmt.Errorf("notificaciones: %w", err)
	}

	// ─── control-de-accesos real, con NOTIFICACIONES_URL hacia Toxiproxy ──
	env.ca, err = startCA(ctx, "control-de-accesos", internalSecret)
	if env.ca != nil && env.ca.c != nil {
		keep(env.ca.c)
	}
	if err != nil {
		return cleanup, fmt.Errorf("control-de-accesos: %w", err)
	}

	fmt.Fprintf(os.Stderr, "[integration] entorno listo: control-de-accesos %s · notificaciones %s · postgres %s\n", env.ca.URL, env.notif.URL, pgHost)
	return cleanup, nil
}

// startCA arranca una instancia de CA. Las pruebas pueden crear otra con un
// INTERNAL_SECRET distinto (S4-09) sin tocar la principal.
func startCA(ctx context.Context, alias, secret string) (*service, error) {
	caBin, err := binary("IT_CA_BIN")
	if err != nil {
		return nil, err
	}
	return startService(ctx, alias, getenv("IT_RUNTIME_IMAGE", getenv("IT_POSTGRES_IMAGE", "postgres:18-alpine")), caBin, caPort, map[string]string{
		"ENV": "development", "PORT": "8080", "JWT_SECRET": devJWTSecret,
		"GATEWAY_SECRET": caGatewaySecret, "INTERNAL_SECRET": secret,
		"DB_HOST": "postgres", "DB_PORT": "5432", "DB_USER": "control_de_accesos",
		"DB_PASSWORD": caDBPassword, "DB_NAME": "control_de_accesos", "DB_SSLMODE": "disable",
		"NOTIFICACIONES_URL": "http://toxiproxy:8666",
	})
}

func startService(ctx context.Context, alias, image, bin string, port nat.Port, envVars map[string]string) (*service, error) {
	logs := &logSink{}
	c, err := start(ctx, testcontainers.ContainerRequest{
		Image:          image,
		Entrypoint:     []string{"/app"},
		Env:            envVars,
		Files:          []testcontainers.ContainerFile{{HostFilePath: bin, ContainerFilePath: "/app", FileMode: 0o755}},
		ExposedPorts:   []string{string(port)},
		Networks:       []string{env.net},
		NetworkAliases: map[string][]string{env.net: {alias}},
		WaitingFor:     wait.ForHTTP("/healthz").WithPort(port).WithStartupTimeout(2 * time.Minute),
		LogConsumerCfg: &testcontainers.LogConsumerConfig{Consumers: []testcontainers.LogConsumer{logs}},
	})
	s := &service{c: c, logs: logs}
	if err != nil {
		return s, err
	}
	hp, err := hostPort(ctx, c, port)
	if err != nil {
		return s, err
	}
	s.URL = "http://" + hp
	return s, nil
}

// applySQL copia los .sql al contenedor de Postgres y los aplica en orden con
// psql, con el rol dueño de la base (igual que db/migrate.sh).
func applySQL(ctx context.Context, pg testcontainers.Container, db, password string, dirs ...string) error {
	for i, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		var files []string
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".sql") && !strings.HasSuffix(e.Name(), ".down.sql") {
				files = append(files, e.Name())
			}
		}
		sort.Strings(files)
		for _, f := range files {
			dst := fmt.Sprintf("/tmp/sql-%s-%d-%s", db, i, f)
			if err := pg.CopyFileToContainer(ctx, filepath.Join(dir, f), dst, 0o644); err != nil {
				return err
			}
			code, out, err := pg.Exec(ctx, []string{"psql", "-v", "ON_ERROR_STOP=1", "-h", "127.0.0.1", "-U", db, "-d", db, "-f", dst},
				tcexec.WithEnv([]string{"PGPASSWORD=" + password, "PGCLIENTENCODING=UTF8"}), tcexec.Multiplexed())
			if err != nil {
				return err
			}
			if code != 0 {
				b, _ := io.ReadAll(out)
				return fmt.Errorf("%s: código %d\n%s", f, code, b)
			}
		}
	}
	return nil
}

func start(ctx context.Context, req testcontainers.ContainerRequest) (testcontainers.Container, error) {
	return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
}

func terminate(c testcontainers.Container) {
	defer func() { _ = recover() }()
	_ = c.Terminate(context.Background())
}

func hostPort(ctx context.Context, c testcontainers.Container, port nat.Port) (string, error) {
	host, err := c.Host(ctx)
	if err != nil {
		return "", err
	}
	p, err := c.MappedPort(ctx, port)
	if err != nil {
		return "", err
	}
	return host + ":" + p.Port(), nil
}

// ─── Registro de los servicios (oráculo del lado de CA) ────────────────────

type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) Accept(entry testcontainers.Log) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(string(entry.Content), "\n"), "\n") {
		l.lines = append(l.lines, line)
	}
}

// Mark devuelve la posición actual, para buscar solo lo que se registró después.
func (l *logSink) Mark() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.lines)
}

// Since devuelve las líneas registradas desde mark que contienen todas las subcadenas.
func (l *logSink) Since(mark int, subs ...string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range l.lines[mark:] {
		ok := true
		for _, s := range subs {
			if !strings.Contains(line, s) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, line)
		}
	}
	return out
}

// ─── Toxiproxy ─────────────────────────────────────────────────────────────

type toxiproxy struct {
	api    string
	client *http.Client
}

func (x *toxiproxy) do(method, path string, body any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, x.api+path, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := x.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, msg)
	}
	return resp.StatusCode, nil
}

func (x *toxiproxy) createProxy(name, listen, upstream string) error {
	_, err := x.do(http.MethodPost, "/proxies", map[string]any{"name": name, "listen": listen, "upstream": upstream, "enabled": true})
	return err
}

// setEnabled abre o cierra el proxy (cerrado: conexión rechazada y las abiertas
// se cortan). Deja registrado que se restaure al final de la prueba.
func (x *toxiproxy) setEnabled(t *testing.T, name string, enabled bool) {
	t.Helper()
	update := func(on bool) error {
		code, err := x.do(http.MethodPatch, "/proxies/"+name, map[string]any{"enabled": on})
		if code == http.StatusMethodNotAllowed || code == http.StatusNotFound {
			_, err = x.do(http.MethodPost, "/proxies/"+name, map[string]any{"enabled": on})
		}
		return err
	}
	if err := update(enabled); err != nil {
		t.Fatalf("toxiproxy: %v", err)
	}
	if !enabled {
		t.Cleanup(func() { _ = update(true) })
	}
}

// addLatency retrasa las respuestas que vuelven por el proxy y la quita al final.
func (x *toxiproxy) addLatency(t *testing.T, name string, ms int) {
	t.Helper()
	toxic := "latency_downstream"
	if _, err := x.do(http.MethodPost, "/proxies/"+name+"/toxics", map[string]any{
		"name": toxic, "type": "latency", "stream": "downstream", "toxicity": 1.0,
		"attributes": map[string]any{"latency": ms, "jitter": 0},
	}); err != nil {
		t.Fatalf("toxiproxy: %v", err)
	}
	t.Cleanup(func() { _, _ = x.do(http.MethodDelete, "/proxies/"+name+"/toxics/"+toxic, nil) })
}

// ─── HTTP ──────────────────────────────────────────────────────────────────

type response struct {
	Status  int
	Body    map[string]any
	Raw     string
	Elapsed time.Duration
}

var client = &http.Client{Timeout: 30 * time.Second}

func call(t *testing.T, method, rawURL string, body any, headers map[string]string) response {
	t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, _ := json.Marshal(b)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, rawURL, rd)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	began := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	r := response{Status: resp.StatusCode, Raw: string(raw), Elapsed: time.Since(began)}
	_ = json.Unmarshal(raw, &r.Body)
	return r
}

// asGateway: cabeceras de confianza que el gateway (fuera de S4) pondría.
func asGateway(userID, role string) map[string]string {
	return map[string]string{
		"X-Gateway-Secret": caGatewaySecret, "X-User-ID": userID,
		"X-Complex-ID": losPinos, "X-Complex-Role": role,
	}
}

func field(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}
