//go:build integration

// Package integration verifica a nivel de integración la sub-estructura
//
//	S1: back de Auth (repositorio de usuarios) + BD de Auth, conector K1
//	    database/sql con el driver pgx/v5 sobre PostgreSQL
//
// Las dos partes son reales: el repositorio de producción
// (internal/infrastructure/repository/postgres) y un PostgreSQL 18 de verdad.
// TestMain crea el entorno con Testcontainers en un puerto que asigna el
// sistema operativo, aplica el MISMO esquema y las MISMAS semillas que usa
// docker-compose (cmd/setup + db/dev-seeds) y al terminar lo destruye.
//
//	prueba (driver) → Repository (pgx/v5) → PostgreSQL 18 efímero
//
// Oráculo: una segunda conexión, independiente de la del repositorio, que lee
// y escribe directo en la BD. El aislamiento entre pruebas es por DELETE de lo
// que cada una creó (no por ROLLBACK, porque el repositorio abre sus propias
// transacciones).
//
// Correr: bash scripts/test-integration-auth-db.sh
package integration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"superapp/auth/internal/infrastructure/repository/postgres"
)

const (
	pgUser     = "auth_db"
	pgPassword = "it-auth-pass"
	pgName     = "auth_db"
)

// pgEnv es un PostgreSQL efímero con el esquema y las semillas de Auth ya aplicados.
type pgEnv struct {
	container testcontainers.Container
	dsn       string
	repo      *postgres.Repository // lado "back": el repositorio real
	repoDB    *sql.DB              // conexión que usa el repositorio
	oracle    *sql.DB              // conexión independiente: oráculo de la BD
}

var env *pgEnv

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	e, err := newPgEnv(ctx)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "no se pudo crear el entorno:", err)
		if e != nil {
			e.close()
		}
		os.Exit(1)
	}
	env = e
	fmt.Printf("[integration] entorno listo: postgres %s\n", e.dsn)
	code := m.Run()
	e.close()
	os.Exit(code)
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// newPgEnv levanta Postgres, aplica migraciones + semillas base (cmd/setup, el
// mismo programa que corre auth-init en docker-compose) y las semillas demo
// (db/dev-seeds), y abre las dos conexiones.
func newPgEnv(ctx context.Context) (*pgEnv, error) {
	e := &pgEnv{}
	req := testcontainers.ContainerRequest{
		Image:        getenv("IT_POSTGRES_IMAGE", "postgres:18-alpine"),
		ExposedPorts: []string{"5432/tcp"},
		Env:          map[string]string{"POSTGRES_USER": pgUser, "POSTGRES_PASSWORD": pgPassword, "POSTGRES_DB": pgName},
		// El entrypoint arranca un servidor temporal para el init y luego el
		// definitivo: el segundo "ready" es el bueno.
		WaitingFor: wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(2 * time.Minute),
	}
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req, Started: true})
	if c != nil {
		e.container = c
	}
	if err != nil {
		return e, fmt.Errorf("postgres: %w", err)
	}
	host, err := c.Host(ctx)
	if err != nil {
		return e, err
	}
	port, err := c.MappedPort(ctx, nat.Port("5432/tcp"))
	if err != nil {
		return e, err
	}
	e.dsn = fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", pgUser, pgPassword, host, port.Port(), pgName)

	authRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return e, err
	}
	setup := exec.CommandContext(ctx, "go", "run", "./cmd/setup")
	setup.Dir = filepath.Join(authRoot, "ms")
	setup.Env = append(os.Environ(), "AUTH_DATABASE_URL="+e.dsn, "AUTH_DB_DIR="+filepath.Join(authRoot, "db"))
	if out, err := setup.CombinedOutput(); err != nil {
		return e, fmt.Errorf("cmd/setup: %w: %s", err, out)
	}
	if err := applyDevSeeds(ctx, e.dsn, filepath.Join(authRoot, "db", "dev-seeds")); err != nil {
		return e, err
	}

	if e.repoDB, err = sql.Open("pgx", e.dsn); err != nil {
		return e, err
	}
	if e.oracle, err = sql.Open("pgx", e.dsn); err != nil {
		return e, err
	}
	e.oracle.SetMaxOpenConns(2)
	if err = e.repoDB.PingContext(ctx); err != nil {
		return e, err
	}
	e.repo = postgres.New(e.repoDB)
	return e, nil
}

// applyDevSeeds ejecuta db/dev-seeds/*.sql (lo mismo que db/init.sh con
// WITH_DEV_SEEDS=1). Protocolo simple: cada archivo trae varias sentencias.
func applyDevSeeds(ctx context.Context, dsn, dir string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return err
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err = conn.Exec(ctx, string(b)); err != nil {
			return fmt.Errorf("dev-seed %s: %w", filepath.Base(f), err)
		}
	}
	return nil
}

func (e *pgEnv) close() {
	if e == nil {
		return
	}
	if e.repoDB != nil {
		_ = e.repoDB.Close()
	}
	if e.oracle != nil {
		_ = e.oracle.Close()
	}
	if e.container != nil {
		func() {
			defer func() { _ = recover() }()
			_ = e.container.Terminate(context.Background())
		}()
	}
}

// ─── Ayudas de las pruebas ─────────────────────────────────────────────────

// cleanupUsers borra por el oráculo (DELETE; las sesiones y los refresh tokens
// caen por ON DELETE CASCADE) los usuarios que la prueba creó.
func cleanupUsers(t *testing.T, db *sql.DB, emails ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, em := range emails {
			_, _ = db.ExecContext(context.Background(), `DELETE FROM auth_users WHERE email_normalized=$1`, strings.ToLower(em))
		}
	})
}
