package access

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"controldeaccesos/internal/notifier"
)

// Caso GS-E4 · notify excluye al actor
// Técnica: Partición en clases de equivalencia.
// Entrada: —
// Debe hacer / esperado: solo el vecino
func TestGSE4_NotifyAddressesTheUnitResidentsExceptTheActor(t *testing.T) {
	complexID, unitID := uuid.New(), uuid.New()
	actor, neighbour := uuid.New(), uuid.New()
	testCases := []struct {
		name               string
		members            []uuid.UUID
		expectedRecipients []uuid.UUID
	}{
		{
			name:               "should address only the neighbour when the actor is also a unit member",
			members:            []uuid.UUID{actor, neighbour},
			expectedRecipients: []uuid.UUID{neighbour},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			svc, n := newNotifyService(tc.members, complexID)
			grant := &AccessGrant{ID: uuid.New(), ComplexID: complexID, UnitID: unitID, VisitorName: "Juan", Method: MethodQR}

			svc.notify(context.Background(), eventGrantCreated, grant, &actor)
			e := waitEvent(t, n)

			assert.Equal(t, tc.expectedRecipients, e.UserIDs)
			require.NotNil(t, e.ComplexID)
			assert.Equal(t, complexID, *e.ComplexID)
			assert.Equal(t, notifier.CategoryAccess, e.Category)
			assert.NotEmpty(t, e.Title)
			assert.Contains(t, e.Body, "Juan")
			assert.Equal(t, grant.ID.String(), e.Data["grant_id"])
		})
	}
}

// Caso GS-E5 · notify de validación
// Técnica: Partición en clases de equivalencia.
// Entrada: —
// Debe hacer / esperado: categoría VISITOR, 2 destinatarios
func TestGSE5_NotifyValidatedUsesTheVisitorCategoryForEveryResident(t *testing.T) {
	complexID := uuid.New()
	a, b := uuid.New(), uuid.New()
	testCases := []struct {
		name               string
		members            []uuid.UUID
		expectedCategory   string
		expectedRecipients int
	}{
		{
			name:               "should use the VISITOR category and address every resident when the grant is validated",
			members:            []uuid.UUID{a, b},
			expectedCategory:   notifier.CategoryVisitor,
			expectedRecipients: 2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			svc, n := newNotifyService(tc.members, complexID)
			grant := &AccessGrant{ID: uuid.New(), ComplexID: complexID, UnitID: uuid.New(), VisitorName: "Juan"}

			svc.notify(context.Background(), eventGrantValidated, grant, nil)
			e := waitEvent(t, n)

			assert.Equal(t, tc.expectedCategory, e.Category)
			assert.Len(t, e.UserIDs, tc.expectedRecipients)
		})
	}
}

// Caso GS-E6 · notify sin destinatarios
// Técnica: Partición en clases de equivalencia.
// Entrada: —
// Debe hacer / esperado: no se envía
func TestGSE6_NotifySkipsWhenThereIsNobodyToTell(t *testing.T) {
	complexID := uuid.New()
	actor := uuid.New()
	testCases := []struct {
		name    string
		members []uuid.UUID
	}{
		{
			name:    "should not send a notification when the actor is the only unit member",
			members: []uuid.UUID{actor},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			svc, n := newNotifyService(tc.members, complexID)
			grant := &AccessGrant{ID: uuid.New(), ComplexID: complexID, UnitID: uuid.New()}

			svc.notify(context.Background(), eventGrantCancelled, grant, &actor)

			select {
			case e := <-n.events:
				assert.Fail(t, "no notification expected", "got %+v", e)
			case <-time.After(200 * time.Millisecond):
			}
		})
	}
}

type chanNotifier struct{ events chan notifier.Event }

func (n chanNotifier) Notify(_ context.Context, e notifier.Event) { n.events <- e }

type membersDirectory struct {
	fakeDirectory
	members []uuid.UUID
}

func (d membersDirectory) GetUnitMemberIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return d.members, nil
}

func newNotifyService(members []uuid.UUID, complexID uuid.UUID) (*service, chanNotifier) {
	n := chanNotifier{events: make(chan notifier.Event, 4)}
	svc := &service{
		directory: membersDirectory{fakeDirectory{complexID: complexID}, members},
		notifier:  n,
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return svc, n
}

func waitEvent(t *testing.T, n chanNotifier) notifier.Event {
	t.Helper()
	select {
	case e := <-n.events:
		return e
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected a notification, got none")
		return notifier.Event{}
	}
}
