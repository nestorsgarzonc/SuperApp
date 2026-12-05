//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"superapp/auth/internal/core/domain"
	coreRepository "superapp/auth/internal/core/ports/repository"
)

func newID(t *testing.T) string {
	t.Helper()
	return uuid.NewString()
}

// TestS1 verifica el conector K1 (repositorio de Auth ↔ PostgreSQL) con las
// dos partes reales. Los nombres coinciden con el documento de verificación.
func TestS1(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db := env.oracle

	t.Run("S1-01 conectividad: conexión e INSERT de prueba al PostgreSQL efímero", func(t *testing.T) {
		require.NoError(t, env.repoDB.PingContext(ctx), "el driver pgx/v5 debe responder")
		var version string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT version()`).Scan(&version))
		require.Contains(t, version, "PostgreSQL")
		state, err := env.container.State(ctx)
		require.NoError(t, err)
		require.True(t, state.Running, "el contenedor debe estar corriendo")

		id, email := newID(t), "s1-01-"+newID(t)[:8]+"@integration.test"
		cleanupUsers(t, db, email)
		_, err = env.repo.CreateUser(ctx, coreRepository.CreateUserParams{ID: id, Email: email, PasswordHash: "h", FullName: "Humo"})
		require.NoError(t, err, "INSERT de prueba")
		var n int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM auth_users WHERE id=$1`, id).Scan(&n))
		require.Equal(t, 1, n, "el oráculo ve la fila que insertó el repositorio")
	})

	t.Run("S1-02 límite superior: correo de 320 caracteres se guarda intacto", func(t *testing.T) {
		email := strings.Repeat("a", 309) + "@domain.com"
		require.Len(t, email, 320)
		id := newID(t)
		cleanupUsers(t, db, email)
		u, err := env.repo.CreateUser(ctx, coreRepository.CreateUserParams{ID: id, Email: email, PasswordHash: "$2b$12$abcdefghijklmnopqrstuv", FullName: "Usuario Test"})
		require.NoError(t, err)
		require.Equal(t, "ACTIVE", u.Status)
		parsed, err := uuid.Parse(u.ID)
		require.NoError(t, err)
		require.Equal(t, uuid.Version(4), parsed.Version(), "ID UUIDv4")
		var gotEmail, gotName, gotHash, gotStatus string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT email,full_name,password_hash,status FROM auth_users WHERE id=$1`, id).Scan(&gotEmail, &gotName, &gotHash, &gotStatus))
		require.Equal(t, email, gotEmail)
		require.Equal(t, "Usuario Test", gotName)
		require.Equal(t, "$2b$12$abcdefghijklmnopqrstuv", gotHash)
		require.Equal(t, "ACTIVE", gotStatus)
	})

	t.Run("S1-03 fuera de borde: correo de 321 caracteres es rechazado por desbordamiento (22001)", func(t *testing.T) {
		email := strings.Repeat("a", 310) + "@domain.com"
		require.Len(t, email, 321)
		cleanupUsers(t, db, email)
		_, err := env.repo.CreateUser(ctx, coreRepository.CreateUserParams{ID: newID(t), Email: email, PasswordHash: "h", FullName: "Fuera de borde"})
		require.Error(t, err, "la BD o la capa de datos debe rechazar un correo de 321 caracteres")
		require.Contains(t, err.Error(), "22001", "SQLSTATE 22001 (string_data_right_truncation)")
	})

	t.Run("S1-04 unicidad: correo con email_normalized repetido devuelve ErrEmailTaken", func(t *testing.T) {
		email := "s1-04-" + newID(t)[:8] + "@integration.test"
		cleanupUsers(t, db, email)
		_, err := env.repo.CreateUser(ctx, coreRepository.CreateUserParams{ID: newID(t), Email: email, PasswordHash: "h", FullName: "Primero"})
		require.NoError(t, err)
		_, err = env.repo.CreateUser(ctx, coreRepository.CreateUserParams{ID: newID(t), Email: email, PasswordHash: "h2", FullName: "Segundo"})
		require.ErrorIs(t, err, domain.ErrEmailTaken)
		var n int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM auth_users WHERE email_normalized=$1`, email).Scan(&n))
		require.Equal(t, 1, n, "ON CONFLICT DO NOTHING: sigue habiendo una sola fila")
	})

	t.Run("S1-05 clase válida: UserByEmail devuelve el usuario y su password_hash", func(t *testing.T) {
		// La fila se siembra por el oráculo con email distinto de email_normalized
		// (como lo deja la capa de caso de uso al normalizar): la búsqueda debe ir
		// contra email_normalized. Con WHERE email=$1 (DF-S1-1) no la encuentra.
		id := newID(t)
		const display, normalized = "Usuario_Activo@Demo.Test", "usuario_activo@demo.test"
		cleanupUsers(t, db, normalized)
		_, err := db.ExecContext(ctx, `INSERT INTO auth_users(id,email,email_normalized,password_hash,full_name) VALUES($1,$2,$3,$4,$5)`, id, display, normalized, "hash-almacenado", "Usuario Activo")
		require.NoError(t, err)
		u, hash, err := env.repo.UserByEmail(ctx, normalized)
		require.NoError(t, err)
		require.NotNil(t, u, "debe encontrar al usuario por email_normalized")
		require.Equal(t, id, u.ID)
		require.Equal(t, display, u.Email)
		require.Equal(t, "Usuario Activo", u.FullName)
		require.Equal(t, "ACTIVE", u.Status)
		require.Equal(t, "hash-almacenado", hash)
	})

	t.Run("S1-06 clase inválida: UserByEmail de un correo inexistente devuelve nil, vacío y sin error", func(t *testing.T) {
		u, hash, err := env.repo.UserByEmail(ctx, "no_existe@demo.test")
		require.NoError(t, err)
		require.Nil(t, u)
		require.Empty(t, hash)
	})

	t.Run("S1-07 transición: DISABLED revoca en la misma transacción las sesiones y los refresh tokens", func(t *testing.T) {
		id, email := newID(t), "s1-07-"+newID(t)[:8]+"@integration.test"
		cleanupUsers(t, db, email)
		_, err := env.repo.CreateUser(ctx, coreRepository.CreateUserParams{ID: id, Email: email, PasswordHash: "h", FullName: "Con sesión"})
		require.NoError(t, err)
		sessionID, refreshID := newID(t), newID(t)
		_, err = db.ExecContext(ctx, `INSERT INTO auth_sessions(id,user_id,expires_at) VALUES($1,$2,now()+interval '1 day')`, sessionID, id)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `INSERT INTO auth_refresh_tokens(id,session_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 day')`, refreshID, sessionID, []byte(refreshID))
		require.NoError(t, err)

		disabled := "DISABLED"
		require.NoError(t, env.repo.UpdateUser(ctx, coreRepository.UpdateUserParams{ID: id, Status: &disabled}))

		var status string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT status FROM auth_users WHERE id=$1`, id).Scan(&status))
		require.Equal(t, "DISABLED", status)
		var sessionRevoked, refreshRevoked sql.NullTime
		require.NoError(t, db.QueryRowContext(ctx, `SELECT revoked_at FROM auth_sessions WHERE id=$1`, sessionID).Scan(&sessionRevoked))
		require.NoError(t, db.QueryRowContext(ctx, `SELECT revoked_at FROM auth_refresh_tokens WHERE id=$1`, refreshID).Scan(&refreshRevoked))
		require.True(t, sessionRevoked.Valid, "la sesión queda revocada")
		require.True(t, refreshRevoked.Valid, "el refresh token queda revocado")
	})

	t.Run("S1-08 excepcional: id inexistente devuelve ErrNotFound en UpdateUser y UserByID", func(t *testing.T) {
		missing := newID(t)
		status := "DISABLED"
		require.ErrorIs(t, env.repo.UpdateUser(ctx, coreRepository.UpdateUserParams{ID: missing, Status: &status}), domain.ErrNotFound)
		_, err := env.repo.UserByID(ctx, missing)
		require.ErrorIs(t, err, domain.ErrNotFound)
	})

	t.Run("S1-09 falla: con el contenedor de PostgreSQL detenido el repositorio devuelve un error manejado", func(t *testing.T) {
		// Entorno propio: detener el contenedor compartido rompería las demás pruebas.
		own, err := newPgEnv(ctx)
		defer own.close()
		require.NoError(t, err)
		// Antes de la falla, la consulta funciona.
		u, _, err := own.repo.UserByEmail(ctx, "ana.garcia@demo.test")
		require.NoError(t, err)
		require.NotNil(t, u, "con la BD arriba, el usuario demo existe")

		stopTimeout := 5 * time.Second
		require.NoError(t, own.container.Stop(ctx, &stopTimeout))

		callCtx, callCancel := context.WithTimeout(ctx, 20*time.Second)
		defer callCancel()
		require.NotPanics(t, func() {
			u, hash, err := own.repo.UserByEmail(callCtx, "ana.garcia@demo.test")
			require.Error(t, err, "debe devolver un error de infraestructura")
			require.False(t, errors.Is(err, sql.ErrNoRows), "no se confunde con «no existe»")
			// Observación: el repositorio devuelve un *domain.User vacío junto con el
			// error (no nil). No se exige nil, pero sí que no traiga datos.
			if u != nil {
				require.Empty(t, u.ID)
			}
			require.Empty(t, hash)
		})
	})

	t.Run("S1-10 tiempos: con la tabla bloqueada, UserByEmail cancela la consulta a los 2 s con DeadlineExceeded", func(t *testing.T) {
		// Retardo inyectado: el oráculo toma un bloqueo exclusivo de auth_users y
		// lo mantiene; la consulta del repositorio queda esperando.
		lockTx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		released := false
		release := func() {
			if !released {
				released = true
				_ = lockTx.Rollback()
			}
		}
		defer release()
		_, err = lockTx.ExecContext(ctx, `LOCK TABLE auth_users IN ACCESS EXCLUSIVE MODE`)
		require.NoError(t, err)

		callCtx, callCancel := context.WithTimeout(ctx, 2*time.Second)
		defer callCancel()
		start := time.Now()
		_, _, err = env.repo.UserByEmail(callCtx, "ana.garcia@demo.test")
		elapsed := time.Since(start)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.GreaterOrEqual(t, elapsed, 2*time.Second, "esperó el plazo completo")
		require.Less(t, elapsed, 5*time.Second, "y no se quedó colgado")

		release()
		// La BD no queda con la consulta colgada: tras soltar el bloqueo responde normal.
		u, _, err := env.repo.UserByEmail(ctx, "ana.garcia@demo.test")
		require.NoError(t, err)
		require.NotNil(t, u)
	})
}
