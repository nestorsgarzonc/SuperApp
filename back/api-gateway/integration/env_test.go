//go:build integration

// Package integration verifica a nivel de integración las sub-estructuras
//
//	K67: api-gateway + auth (+ Redis de revocación), conectores K6 y K7 (fuera de las 4 sub-estructuras evaluadas)
//	S2: api-gateway + control-de-accesos, conector K2
//
// Las dependencias reales (Postgres, Redis, auth, control-de-accesos y
// Toxiproxy) las crea TestMain con Testcontainers en una red propia y en
// puertos libres; al terminar se destruyen. El gateway corre en el proceso de
// la prueba, con sus clientes reales (JWKS, membresías, revocación), para poder
// variar su configuración en cada caso.
//
// Entre el gateway y cada servicio hay:
//
//	gateway → tap (registra lo que cruza) → Toxiproxy (inyecta fallas) → servicio
//
// Correr: bash scripts/test-integration-gateway.sh
package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"superapp/api-gateway/internal/authn"
	"superapp/api-gateway/internal/config"
	"superapp/api-gateway/internal/gateway"
	"superapp/api-gateway/internal/membership"
	"superapp/api-gateway/internal/ratelimit"
	"superapp/api-gateway/internal/revocation"
)

// Datos demo (back/auth/db/dev-seeds y back/control-de-accesos/db/seeds). Solo se leen.
const (
	anaID      = "10000000-0000-0000-0000-000000000001" // residente de Los Pinos (A-101)
	luisID     = "10000000-0000-0000-0000-000000000003" // guardia de Los Pinos
	losPinos   = "00000000-0000-0000-0000-000000000001"
	altoBosque = "00000000-0000-0000-0000-000000000002" // Ana no es miembro
	anaEmail   = "ana.garcia@demo.test"
	demoPass   = "Demo-Pass-2026!"

	issuer        = "http://auth:8081"
	audience      = "superapp-api"
	revokedPrefix = "auth:revoked:sid:" // contrato de docs/api-gateway.md (no se toma del código)
)

// Credenciales y secretos de la corrida: se generan al azar en cada ejecución,
// solo existen dentro de los contenedores efímeros y nunca quedan en el código.
var (
	tenantSecret    = randomSecret(24) // 48 caracteres (auth exige 32 o más)
	internalSecret  = randomSecret(16)
	caGatewaySecret = randomSecret(16)
	devJWTSecret    = randomSecret(16)
	pgPassword      = randomSecret(12)
	authDBPassword  = randomSecret(12)
	caDBPassword    = randomSecret(12)
	notifDBPassword = randomSecret(12)
)

func randomSecret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

type environment struct {
	postgres testcontainers.Container
	toxi     *toxiproxy
	redis    *redis.Client // conexión directa: oráculo del lado de Redis

	authDirect   string // auth a través de Toxiproxy, sin pasar por el gateway
	caDirect     string // control-de-accesos a través de Toxiproxy
	redisViaToxi string // host:puerto de Redis a través de Toxiproxy (lo usa el gateway)

	tapAuth *tap // gateway → auth
	tapCA   *tap // gateway → control-de-accesos (S2)
	stubCA  *tap // control-de-accesos sustituido (K67: está fuera de la sub-estructura)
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

func image(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func setup(ctx context.Context) (func(), error) {
	var stops []func()
	cleanup := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	keep := func(c testcontainers.Container) {
		stops = append(stops, func() { terminate(c) })
	}

	nw, err := network.New(ctx)
	if err != nil {
		return cleanup, fmt.Errorf("red: %w", err)
	}
	stops = append(stops, func() { _ = nw.Remove(context.Background()) })
	on := func(alias string) ([]string, map[string][]string) {
		return []string{nw.Name}, map[string][]string{nw.Name: {alias}}
	}

	// ─── Datos ──────────────────────────────────────────────────────────
	initDB, err := filepath.Abs("../../../infra/docker/postgres/init-databases.sh")
	if err != nil {
		return cleanup, err
	}
	nets, aliases := on("postgres")
	pg, err := start(ctx, testcontainers.ContainerRequest{
		Image: "postgres:18-alpine",
		Env: map[string]string{
			"POSTGRES_USER": "postgres", "POSTGRES_PASSWORD": pgPassword,
			"AUTH_DB_PASSWORD": authDBPassword, "CONTROL_ACCESOS_DB_PASSWORD": caDBPassword, "NOTIFICACIONES_DB_PASSWORD": notifDBPassword,
		},
		Files:          []testcontainers.ContainerFile{{HostFilePath: initDB, ContainerFilePath: "/docker-entrypoint-initdb.d/00-init-databases.sh", FileMode: 0o755}},
		ExposedPorts:   []string{"5432/tcp"},
		Networks:       nets,
		NetworkAliases: aliases,
		WaitingFor:     wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(2 * time.Minute),
	})
	if pg != nil {
		keep(pg)
	}
	if err != nil {
		return cleanup, fmt.Errorf("postgres: %w", err)
	}
	env.postgres = pg

	nets, aliases = on("redis")
	rd, err := start(ctx, testcontainers.ContainerRequest{
		Image:          "redis:8-alpine",
		Cmd:            []string{"redis-server", "--save", "", "--appendonly", "no"},
		ExposedPorts:   []string{"6379/tcp"},
		Networks:       nets,
		NetworkAliases: aliases,
		WaitingFor:     wait.ForLog("Ready to accept connections").WithStartupTimeout(time.Minute),
	})
	if rd != nil {
		keep(rd)
	}
	if err != nil {
		return cleanup, fmt.Errorf("redis: %w", err)
	}
	redisDirect, err := hostPort(ctx, rd, "6379/tcp")
	if err != nil {
		return cleanup, err
	}
	env.redis = redis.NewClient(&redis.Options{Addr: redisDirect})
	stops = append(stops, func() { _ = env.redis.Close() })

	// ─── auth: esquema y usuarios demo, luego el servicio ──────────────
	authDB := (&url.URL{Scheme: "postgres", User: url.UserPassword("auth_db", authDBPassword), Host: "postgres:5432", Path: "/auth_db", RawQuery: "sslmode=disable"}).String()
	if err := runOnce(ctx, testcontainers.ContainerRequest{
		Image:    image("IT_AUTH_INIT_IMAGE", "superapp-it/auth-init:local"),
		Env:      map[string]string{"AUTH_DATABASE_URL": authDB, "KEYS_DIR": "/tmp", "WITH_DEV_SEEDS": "1"},
		Networks: []string{nw.Name},
	}); err != nil {
		return cleanup, fmt.Errorf("auth-init: %w", err)
	}
	keyFile, err := writeSigningKey()
	if err != nil {
		return cleanup, err
	}
	stops = append(stops, func() { _ = os.Remove(keyFile) })
	nets, aliases = on("auth")
	au, err := start(ctx, testcontainers.ContainerRequest{
		Image: image("IT_AUTH_IMAGE", "superapp-it/auth:local"),
		Env: map[string]string{
			"AUTH_ADDR": ":8081", "AUTH_DATABASE_URL": authDB,
			"JWT_PRIVATE_KEY_FILE": "/tmp/jwt-private.pem", "JWT_ISSUER": issuer, "JWT_AUDIENCE": audience,
			"GATEWAY_TENANT_HMAC_SECRET": tenantSecret, "REDIS_URL": "redis://redis:6379/0",
		},
		Files:          []testcontainers.ContainerFile{{HostFilePath: keyFile, ContainerFilePath: "/tmp/jwt-private.pem", FileMode: 0o444}},
		ExposedPorts:   []string{"8081/tcp"},
		Networks:       nets,
		NetworkAliases: aliases,
		WaitingFor:     wait.ForHTTP("/.well-known/jwks.json").WithPort("8081/tcp").WithStartupTimeout(2 * time.Minute),
	})
	if au != nil {
		keep(au)
	}
	if err != nil {
		return cleanup, fmt.Errorf("auth: %w", err)
	}

	// ─── control-de-accesos: migraciones y seeds, luego el servicio ────
	caDB := map[string]string{
		"DB_HOST": "postgres", "DB_PORT": "5432", "DB_USER": "control_de_accesos",
		"DB_PASSWORD": caDBPassword, "DB_NAME": "control_de_accesos", "DB_SSLMODE": "disable",
	}
	migrateEnv := map[string]string{"WITH_SEEDS": "1"}
	caEnv := map[string]string{
		"ENV": "development", "PORT": "8080", "JWT_SECRET": devJWTSecret,
		"GATEWAY_SECRET": caGatewaySecret, "INTERNAL_SECRET": internalSecret,
	}
	for k, v := range caDB {
		migrateEnv[k], caEnv[k] = v, v
	}
	if err := runOnce(ctx, testcontainers.ContainerRequest{
		Image:    image("IT_CA_MIGRATE_IMAGE", "superapp-it/ca-migrate:local"),
		Env:      migrateEnv,
		Networks: []string{nw.Name},
	}); err != nil {
		return cleanup, fmt.Errorf("control-de-accesos-migrate: %w", err)
	}
	nets, aliases = on("control-de-accesos")
	ca, err := start(ctx, testcontainers.ContainerRequest{
		Image:          image("IT_CA_IMAGE", "superapp-it/ca:local"),
		Env:            caEnv,
		ExposedPorts:   []string{"8080/tcp"},
		Networks:       nets,
		NetworkAliases: aliases,
		WaitingFor:     wait.ForHTTP("/healthz").WithPort("8080/tcp").WithStartupTimeout(2 * time.Minute),
	})
	if ca != nil {
		keep(ca)
	}
	if err != nil {
		return cleanup, fmt.Errorf("control-de-accesos: %w", err)
	}

	// ─── Toxiproxy: un proxy por conector, para inyectar fallas ────────
	nets, aliases = on("toxiproxy")
	tx, err := start(ctx, testcontainers.ContainerRequest{
		Image:          image("IT_TOXIPROXY_IMAGE", "ghcr.io/shopify/toxiproxy:2.12.0"),
		ExposedPorts:   []string{"8474/tcp", "8666/tcp", "8667/tcp", "8668/tcp"},
		Networks:       nets,
		NetworkAliases: aliases,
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
		{"auth", "0.0.0.0:8666", "auth:8081"},
		{"ca", "0.0.0.0:8667", "control-de-accesos:8080"},
		{"redis", "0.0.0.0:8668", "redis:6379"},
	} {
		if err := env.toxi.createProxy(p.name, p.listen, p.upstream); err != nil {
			return cleanup, fmt.Errorf("toxiproxy %s: %w", p.name, err)
		}
	}
	authToxi, err := hostPort(ctx, tx, "8666/tcp")
	if err != nil {
		return cleanup, err
	}
	caToxi, err := hostPort(ctx, tx, "8667/tcp")
	if err != nil {
		return cleanup, err
	}
	if env.redisViaToxi, err = hostPort(ctx, tx, "8668/tcp"); err != nil {
		return cleanup, err
	}
	env.authDirect, env.caDirect = "http://"+authToxi, "http://"+caToxi

	// ─── Taps y stub ────────────────────────────────────────────────────
	env.tapAuth = newTap(env.authDirect)
	env.tapCA = newTap(env.caDirect)
	env.stubCA = newStub(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/users/") {
			writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"role": "RESIDENT"}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "data": map[string]any{"stub": true}})
	})
	stops = append(stops, env.tapAuth.Close, env.tapCA.Close, env.stubCA.Close)

	fmt.Fprintf(os.Stderr, "[integration] entorno listo: auth %s · control-de-accesos %s · redis %s\n", env.authDirect, env.caDirect, redisDirect)
	return cleanup, nil
}

func start(ctx context.Context, req testcontainers.ContainerRequest) (testcontainers.Container, error) {
	return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
}

// runOnce corre un contenedor de inicialización hasta que termina y exige código 0.
func runOnce(ctx context.Context, req testcontainers.ContainerRequest) error {
	req.WaitingFor = wait.ForExit().WithExitTimeout(5 * time.Minute)
	c, err := start(ctx, req)
	if c != nil {
		defer terminate(c)
	}
	if err != nil {
		return err
	}
	st, err := c.State(ctx)
	if err != nil {
		return err
	}
	if st.ExitCode != 0 {
		logs := ""
		if rc, err := c.Logs(ctx); err == nil {
			b, _ := io.ReadAll(rc)
			logs = string(b)
		}
		return fmt.Errorf("terminó con código %d:\n%s", st.ExitCode, logs)
	}
	return nil
}

// terminate destruye un contenedor; tolera el valor parcial que deja un error al crearlo.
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

// writeSigningKey crea la llave RS256 de auth para esta corrida (PEM PKCS#1).
func writeSigningKey() (string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "it-jwt-*.pem")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := pem.Encode(f, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}); err != nil {
		return "", err
	}
	return f.Name(), nil
}

// ─── Gateway real en el proceso de la prueba ─────────────────────────────

type gwOptions struct {
	ca              string // URL base de control-de-accesos (tap en S2, stub en K67)
	internalSecret  string
	caSecret        string
	upstreamTimeout time.Duration
}

type gw struct {
	URL      string
	verifier *authn.Verifier
	logs     *syncBuffer
}

func s3Options() gwOptions {
	return gwOptions{ca: env.stubCA.URL, internalSecret: internalSecret, caSecret: caGatewaySecret, upstreamTimeout: 30 * time.Second}
}

func s4Options() gwOptions {
	return gwOptions{ca: env.tapCA.URL, internalSecret: internalSecret, caSecret: caGatewaySecret, upstreamTimeout: 30 * time.Second}
}

// newGateway arma un gateway nuevo (cachés vacías) y carga el JWKS de auth.
func newGateway(t *testing.T, o gwOptions) *gw {
	t.Helper()
	authURL, caURL := mustURL(t, env.tapAuth.URL), mustURL(t, o.ca)
	cfg := config.Config{
		Env:              "production",
		Port:             "0",
		Auth:             config.Upstream{URL: authURL},
		ControlDeAccesos: config.Upstream{URL: caURL, Secret: o.caSecret},
		Notificaciones:   config.Upstream{URL: mustURL(t, "http://127.0.0.1:9"), Secret: "unused"},
		AuthJWKSURL:      env.tapAuth.URL + "/.well-known/jwks.json",
		AuthIssuer:       issuer,
		AuthAudience:     audience,
		AuthTenantSecret: tenantSecret,
		InternalSecret:   o.internalSecret,
		// Límites altos: los inicios de sesión de la suite no deben activar el 429.
		PublicRatePerMin: 1000,
		UserRatePerMin:   1000,
		MaxBodyBytes:     1 << 20,
		UpstreamTimeout:  o.upstreamTimeout,
		RoleCacheTTL:     60 * time.Second,
	}
	verifier := authn.NewVerifier(authn.Config{JWKSURL: cfg.AuthJWKSURL, Issuer: issuer, Audience: audience})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := verifier.Warm(ctx); err != nil {
		t.Fatalf("el gateway no pudo cargar el JWKS de auth: %v", err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: env.redisViaToxi, MaxRetries: -1, DialTimeout: time.Second, ReadTimeout: time.Second})
	t.Cleanup(func() { _ = rdb.Close() })
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	roles := membership.NewResolver(caURL, o.internalSecret, cfg.RoleCacheTTL, nil)
	g := gateway.New(cfg, verifier, roles, revocation.NewRedis(rdb), ratelimit.NewMemory(), logger)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return &gw{URL: srv.URL, verifier: verifier, logs: logs}
}

// ─── Tap: proxy transparente que registra lo que cruza el conector ───────

type record struct {
	Method string
	Path   string
	Header http.Header
	Status int // 0 = sin respuesta (conexión cortada o todavía esperando)
}

type tap struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []*record
}

type recordKey struct{}

func newTap(target string) *tap {
	u, err := url.Parse(target)
	if err != nil {
		panic(err)
	}
	t := &tap{}
	rp := httputil.NewSingleHostReverseProxy(u)
	rp.ModifyResponse = func(resp *http.Response) error {
		if rec, ok := resp.Request.Context().Value(recordKey{}).(*record); ok {
			t.mu.Lock()
			rec.Status = resp.StatusCode
			t.mu.Unlock()
		}
		return nil
	}
	// Si el servicio no contesta o la conexión se cae, el tap corta también la
	// suya: el gateway debe ver la misma falla, no un 502 inventado por el tap.
	rp.ErrorHandler = func(http.ResponseWriter, *http.Request, error) { panic(http.ErrAbortHandler) }
	t.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := t.add(r)
		rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), recordKey{}, rec)))
	}))
	return t
}

// newStub sustituye un servicio fuera de la sub-estructura y también registra.
func newStub(h http.HandlerFunc) *tap {
	t := &tap{}
	t.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := t.add(r)
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		h(sw, r)
		t.mu.Lock()
		rec.Status = sw.status
		t.mu.Unlock()
	}))
	return t
}

func (t *tap) add(r *http.Request) *record {
	rec := &record{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone()}
	t.mu.Lock()
	t.reqs = append(t.reqs, rec)
	t.mu.Unlock()
	return rec
}

func (t *tap) Reset() {
	t.mu.Lock()
	t.reqs = nil
	t.mu.Unlock()
}

// Find devuelve las peticiones con ese método cuyo path es exacto o, si
// termina en "*", empieza por el prefijo.
func (t *tap) Find(method, path string) []record {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []record
	for _, r := range t.reqs {
		match := r.Path == path
		if p, ok := strings.CutSuffix(path, "*"); ok {
			match = strings.HasPrefix(r.Path, p)
		}
		if r.Method == method && match {
			out = append(out, *r)
		}
	}
	return out
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) { w.status = code; w.ResponseWriter.WriteHeader(code) }

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// ─── Toxiproxy (API HTTP, sin cliente extra) ─────────────────────────────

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

// setEnabled abre o cierra el proxy: cerrado, el puerto rechaza conexiones.
// Deja registrado que se restaure al final de la prueba.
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

// addLatency retrasa las respuestas del servicio y la quita al final de la prueba.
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

// ─── HTTP y oráculos ─────────────────────────────────────────────────────

type response struct {
	Status int
	Body   map[string]any
	Raw    string
}

var client = &http.Client{Timeout: 30 * time.Second}

func call(t *testing.T, method, rawURL string, body any, headers map[string]string) response {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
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
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := response{Status: resp.StatusCode, Raw: string(raw)}
	_ = json.Unmarshal(raw, &out.Body)
	return out
}

func bearer(token string, extra ...string) map[string]string {
	h := map[string]string{"Authorization": "Bearer " + token}
	for i := 0; i+1 < len(extra); i += 2 {
		h[extra[i]] = extra[i+1]
	}
	return h
}

// errorCode lee error.code del sobre {success: false, error: {code, message}}.
func errorCode(r response) string {
	if e, ok := r.Body["error"].(map[string]any); ok {
		s, _ := e["code"].(string)
		return s
	}
	return ""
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

// login inicia sesión como Ana a través del gateway y devuelve los tokens.
func login(t *testing.T, gwURL string) (access, refresh string) {
	t.Helper()
	r := call(t, http.MethodPost, gwURL+"/api/v1/auth/login",
		map[string]any{"email": anaEmail, "password": demoPass, "device_name": "integration"}, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("login: esperado 200, llegó %d: %s", r.Status, r.Raw)
	}
	tokens, _ := field(r.Body, "tokens").(map[string]any)
	if tokens == nil { // por si auth lo envuelve en {success, data}
		tokens, _ = field(r.Body, "data", "tokens").(map[string]any)
	}
	access, _ = tokens["access_token"].(string)
	refresh, _ = tokens["refresh_token"].(string)
	if access == "" || refresh == "" {
		t.Fatalf("login sin tokens: %s", r.Raw)
	}
	return access, refresh
}

func unverified(t *testing.T, token string) (*jwt.Token, jwt.MapClaims) {
	t.Helper()
	claims := jwt.MapClaims{}
	tok, _, err := jwt.NewParser().ParseUnverified(token, claims)
	if err != nil {
		t.Fatalf("token ilegible: %v", err)
	}
	return tok, claims
}

// psql consulta la base directamente: el oráculo está del otro lado del conector.
func psql(t *testing.T, db, query string) string {
	t.Helper()
	code, out, err := env.postgres.Exec(context.Background(), []string{"psql", "-U", "postgres", "-d", db, "-tAc", query}, tcexec.Multiplexed())
	if err != nil || code != 0 {
		var b []byte
		if out != nil {
			b, _ = io.ReadAll(out)
		}
		t.Fatalf("psql (%d): %v %s", code, err, b)
	}
	b, _ := io.ReadAll(out)
	return strings.TrimSpace(string(b))
}

func countSessions(t *testing.T, userID string) int {
	t.Helper()
	n, err := strconv.Atoi(psql(t, "auth_db", "SELECT count(*) FROM auth_sessions WHERE user_id = '"+userID+"'"))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
