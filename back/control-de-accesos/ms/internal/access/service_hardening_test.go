package access

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"controldeaccesos/internal/qrsystem"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── C5: el lote es todo-o-nada ───────────────────────────────────────────────

// Caso GS-E1 · lote todo-o-nada si el QR falla a mitad
// Técnica: Transición de estados, Adivinación de errores.
// Entrada: —
// Debe hacer / esperado: ErrUnavailable; 0 escrituras
func TestGSE1_QRBatchWritesNothingWhenTheQRSystemFailsMidway(t *testing.T) {
	testCases := []struct {
		name                  string
		quantity              int
		failAfter             int
		expectedTxCalls       int
		expectedSingleCreates int
	}{
		{
			name:      "should return ErrUnavailable and write nothing when the QR system fails on the 4th code",
			quantity:  10,
			failAfter: 3, // emite 3 códigos y el 4.º falla
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			complexID, user, unit := uuid.New(), uuid.New(), uuid.New()
			repo := &fakeRepo{}
			svc := newTestService(repo, &fakeQR{failAfter: tc.failAfter}, complexID)

			_, err := svc.CreateQRBatch(context.Background(), complexID, user, batchReq(unit, tc.quantity))

			assert.ErrorIs(t, err, qrsystem.ErrUnavailable)
			assert.Equal(t, tc.expectedTxCalls, repo.txCalls, "a failed batch must write NOTHING")
			assert.Equal(t, tc.expectedSingleCreates, repo.singleCreates)
		})
	}
}

// Caso GS-E2 · lote en una transacción, códigos únicos
// Técnica: Partición en clases de equivalencia.
// Entrada: 25
// Debe hacer / esperado: 1 tx, 25 pases
func TestGSE2_QRBatchInsertsEverythingInOneTransaction(t *testing.T) {
	testCases := []struct {
		name                  string
		quantity              int
		expectedGrants        int
		expectedTxCalls       int
		expectedSingleCreates int
	}{
		{
			name:            "should insert 25 grants with unique codes in one transaction when the QR system works",
			quantity:        25,
			expectedGrants:  25,
			expectedTxCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			complexID, user, unit := uuid.New(), uuid.New(), uuid.New()
			repo := &fakeRepo{}
			svc := newTestService(repo, &fakeQR{failAfter: -1}, complexID)

			grants, err := svc.CreateQRBatch(context.Background(), complexID, user, batchReq(unit, tc.quantity))

			require.NoError(t, err)
			assert.Len(t, grants, tc.expectedGrants)
			assert.Equal(t, tc.expectedTxCalls, repo.txCalls, "all inserts must go through ONE transaction")
			assert.Equal(t, tc.expectedSingleCreates, repo.singleCreates)
			seen := map[string]bool{}
			for _, r := range repo.txReqs[0] {
				assert.NotEmpty(t, r.qrCode, "every grant needs a code issued by the QR system")
				assert.False(t, seen[r.qrCode], "codes must be unique: %q", r.qrCode)
				seen[r.qrCode] = true
			}
		})
	}
}

// ── C1: nadie lista los pases de unidades ajenas ─────────────────────────────

// Caso GS-E3 · listado acotado a unidades del usuario
// Técnica: Partición en clases de equivalencia.
// Entrada: —
// Debe hacer / esperado: consulta por usuario, no por complejo
func TestGSE3_ListingQRAndPreAuthIsScopedToTheCallersUnits(t *testing.T) {
	testCases := []struct {
		name            string
		expectedMethods []string
	}{
		{
			name:            "should query by the caller and never by the whole complex when listing QR and pre-auth passes",
			expectedMethods: []string{MethodQR, MethodPreAuth},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			complexID, user := uuid.New(), uuid.New()
			repo := &fakeRepo{}
			svc := newTestService(repo, &fakeQR{failAfter: -1}, complexID)

			_, qrErr := svc.GetQRCodes(context.Background(), complexID, user)
			_, preAuthErr := svc.GetPreAuthorizations(context.Background(), complexID, user)

			require.NoError(t, qrErr)
			require.NoError(t, preAuthErr)
			assert.Zero(t, repo.complexCalls, "listing must never fall back to the complex-wide query")
			require.Len(t, repo.forUserCalls, len(tc.expectedMethods))
			for i, c := range repo.forUserCalls {
				assert.Equal(t, user, c.userID)
				assert.Equal(t, complexID, c.complexID)
				assert.Equal(t, tc.expectedMethods[i], c.method)
			}
		})
	}
}

// ── fakes ────────────────────────────────────────────────────────────────────

type fakeRepo struct {
	Repository // lo no usado en estas pruebas provoca panic: así se nota

	mu            sync.Mutex
	txCalls       int
	txReqs        [][]CreateAccessGrantRequest
	singleCreates int
	forUserCalls  []forUserCall
	complexCalls  int
}

type forUserCall struct {
	complexID, userID uuid.UUID
	method            string
}

func (f *fakeRepo) CreateAccessGrant(_ context.Context, _ uuid.UUID, _ CreateAccessGrantRequest, _ uuid.UUID) (*AccessGrant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.singleCreates++
	return &AccessGrant{ID: uuid.New()}, nil
}

func (f *fakeRepo) CreateAccessGrantsTx(_ context.Context, _, _ uuid.UUID, reqs []CreateAccessGrantRequest) ([]*AccessGrant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.txCalls++
	f.txReqs = append(f.txReqs, reqs)
	out := make([]*AccessGrant, len(reqs))
	for i := range reqs {
		out[i] = &AccessGrant{ID: uuid.New(), QRCodeHash: &reqs[i].qrCode}
	}
	return out, nil
}

func (f *fakeRepo) GetComplexAccessGrantsForUser(_ context.Context, complexID, userID uuid.UUID, method string) ([]*AccessGrant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forUserCalls = append(f.forUserCalls, forUserCall{complexID, userID, method})
	return nil, nil
}

func (f *fakeRepo) GetComplexAccessGrants(context.Context, uuid.UUID, *string, *string) ([]*AccessGrant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.complexCalls++
	return nil, nil
}

type fakeDirectory struct{ complexID uuid.UUID }

func (d fakeDirectory) GetUnitComplexID(context.Context, uuid.UUID) (uuid.UUID, bool, error) {
	return d.complexID, true, nil
}
func (fakeDirectory) GetUnitName(context.Context, uuid.UUID) (string, error) { return "A-101", nil }
func (fakeDirectory) GetUserDisplayName(context.Context, uuid.UUID) (string, error) {
	return "Ana", nil
}

func (fakeDirectory) GetUnitMemberIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

type memberOfEverything struct{}

func (memberOfEverything) IsUserAssociatedWithUnit(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

// fakeQR succeeds failAfter times and then reports the system unavailable.
type fakeQR struct {
	mu        sync.Mutex
	issued    int
	failAfter int // -1: nunca falla
}

func (q *fakeQR) Issue(context.Context) (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failAfter >= 0 && q.issued >= q.failAfter {
		return "", &qrsystem.UnavailableError{Cause: qrsystem.CauseCircuitOpen, RetryAfter: time.Second}
	}
	q.issued++
	return uuid.NewString(), nil
}
func (q *fakeQR) Scan(context.Context) error { return nil }
func (q *fakeQR) Availability() qrsystem.Public {
	return qrsystem.Public{Available: true, State: "CLOSED"}
}

func newTestService(repo Repository, qr QRSystem, complexID uuid.UUID) Service {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewService(repo, fakeDirectory{complexID: complexID}, memberOfEverything{}, nil, nil, qr, logger)
}

func batchReq(unit uuid.UUID, n int) CreateQRBatchRequest {
	return CreateQRBatchRequest{
		UnitID: unit, Quantity: n,
		ValidFrom:  time.Now(),
		ValidUntil: time.Now().Add(2 * time.Hour),
	}
}
