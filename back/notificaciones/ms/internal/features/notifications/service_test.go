package notifications

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/notificaciones/internal/platform/apperr"
	"superapp/notificaciones/internal/platform/push"
)

func TestDispatch_Validation(t *testing.T) {
	testCases := []struct {
		name   string
		mutate func(ev *DispatchInput)
	}{
		{
			name:   "should return a validation error when the title is empty after sanitizing",
			mutate: func(ev *DispatchInput) { ev.Title = " \x00\x07 " },
		},
		{
			name:   "should return a validation error when the category is unknown",
			mutate: func(ev *DispatchInput) { ev.Category = "NOPE" },
		},
		{
			name:   "should return a validation error when the event id is missing",
			mutate: func(ev *DispatchInput) { ev.EventID = "" },
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(newFakeRepo(), nil, nil, nil)
			ev := validEvent()
			tc.mutate(&ev)

			err := svc.Dispatch(context.Background(), ev)

			assert.True(t, apperr.IsValidation(err))
		})
	}
}

func TestDispatch_Recipients(t *testing.T) {
	a, b, muted := uuid.New(), uuid.New(), uuid.New()
	testCases := []struct {
		name             string
		event            func() DispatchInput
		muted            mutedChecker
		expectedUsers    []uuid.UUID
		expectedNoComplx bool
	}{
		{
			name:          "should filter muted recipients and dedupe when the event has repeated and muted users",
			event:         func() DispatchInput { return eventFor(a, b, a, muted) },
			muted:         mutedChecker{muted: true},
			expectedUsers: []uuid.UUID{a, b},
		},
		{
			name:          "should record the event without rows when everyone is muted",
			event:         func() DispatchInput { return eventFor(muted) },
			muted:         mutedChecker{muted: true},
			expectedUsers: []uuid.UUID{},
		},
		{
			name: "should allow an account-level event without complex when the category is ACCOUNT",
			event: func() DispatchInput {
				ev := validEvent()
				ev.ComplexID = nil
				ev.Category = "ACCOUNT"
				return ev
			},
			expectedNoComplx: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepo()
			var checker DeliveryChecker
			if tc.muted != nil {
				checker = tc.muted
			}
			svc := newTestService(repo, nil, nil, checker)
			ev := tc.event()

			err := svc.Dispatch(context.Background(), ev)

			require.NoError(t, err)
			require.Len(t, repo.created, 1)
			if tc.expectedUsers != nil {
				assert.ElementsMatch(t, tc.expectedUsers, repo.created[0].UserIDs)
			}
			if tc.expectedNoComplx {
				assert.Nil(t, repo.created[0].ComplexID)
			}
		})
	}
}

func TestDispatch_Delivery(t *testing.T) {
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should record a delivery status per recipient when pushes succeed, partially fail or fail",
			run: func(t *testing.T) {
				ok, partial, failed, noDevice := uuid.New(), uuid.New(), uuid.New(), uuid.New()
				repo := newFakeRepo()
				tokens := &fakeTokens{byUser: map[uuid.UUID][]string{
					ok:      {"ok-1"},
					partial: {"partial-good", "partial-stale"},
					failed:  {"failed-1"},
				}}
				pusher := &fakePusher{result: func(m push.Message) (push.Result, error) {
					switch m.Tokens[0] {
					case "partial-good":
						return push.Result{Failed: []string{"partial-stale"}, Unregistered: []string{"partial-stale"}}, nil
					case "failed-1":
						return push.Result{}, errors.New("fcm down")
					}
					return push.Result{}, nil
				}}
				svc := newTestService(repo, tokens, pusher, nil)

				require.NoError(t, svc.Dispatch(context.Background(), eventFor(ok, partial, failed, noDevice)))
				svc.Wait()

				assert.Len(t, pusher.sent, 3, "users without devices are not pushed")
				assert.Len(t, repo.deliveries, 3, "users without devices stay INBOX_ONLY")
				assert.ElementsMatch(t,
					[]string{DeliveryStatusPushSent, DeliveryStatusPushPartial, DeliveryStatusPushFailed},
					values(repo.deliveries))
				assert.Equal(t, []string{"partial-stale"}, tokens.deleted, "unregistered tokens are pruned")
			},
		},
		{
			name: "should persist the event once when the same event id is delivered twice",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				svc := newTestService(repo, nil, nil, nil)
				ev := validEvent()

				require.NoError(t, svc.Dispatch(context.Background(), ev))
				require.NoError(t, svc.Dispatch(context.Background(), ev), "redelivery is not an error")

				assert.Len(t, repo.created, 1)
			},
		},
		{
			name: "should push with high priority when the category is critical",
			run: func(t *testing.T) {
				u := uuid.New()
				pusher := &fakePusher{}
				svc := newTestService(newFakeRepo(), &fakeTokens{byUser: map[uuid.UUID][]string{u: {"t"}}}, pusher, nil)
				ev := validEvent()
				ev.UserIDs = []uuid.UUID{u}
				ev.Category = "SOS"

				require.NoError(t, svc.Dispatch(context.Background(), ev))
				svc.Wait()

				require.Len(t, pusher.sent, 1)
				assert.True(t, pusher.sent[0].Critical)
			},
		},
		{
			name: "should return a transient error when the repository fails",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				repo.createErr = errors.New("connection refused")
				svc := newTestService(repo, nil, nil, nil)

				err := svc.Dispatch(context.Background(), validEvent())

				require.Error(t, err)
				assert.False(t, apperr.IsValidation(err), "DB errors must be retried, not dead-lettered")
			},
		},
		{
			name: "should finish the push when the caller context is cancelled",
			run: func(t *testing.T) {
				u := uuid.New()
				repo := newFakeRepo()
				release := make(chan struct{})
				pusher := &fakePusher{result: func(push.Message) (push.Result, error) {
					<-release
					return push.Result{}, nil
				}}
				svc := newTestService(repo, &fakeTokens{byUser: map[uuid.UUID][]string{u: {"t"}}}, pusher, nil)
				ctx, cancel := context.WithCancel(context.Background())

				require.NoError(t, svc.Dispatch(ctx, eventFor(u)), "Dispatch returns once the inbox is written, before push completes")
				cancel()
				close(release)
				svc.Wait()

				assert.Equal(t, []string{DeliveryStatusPushSent}, values(repo.deliveries))
			},
		},
		{
			name: "should not queue a critical push behind a non-critical broadcast",
			run: func(t *testing.T) {
				block := make(chan struct{})
				criticalSent := make(chan struct{})
				pusher := &fakePusher{result: func(m push.Message) (push.Result, error) {
					if m.Critical {
						close(criticalSent)
						return push.Result{}, nil
					}
					<-block
					return push.Result{}, nil
				}}
				broadcast := make([]uuid.UUID, pushConcurrency+5)
				tokens := map[uuid.UUID][]string{}
				for i := range broadcast {
					broadcast[i] = uuid.New()
					tokens[broadcast[i]] = []string{"t"}
				}
				sosUser := uuid.New()
				tokens[sosUser] = []string{"sos"}
				svc := newTestService(newFakeRepo(), &fakeTokens{byUser: tokens}, pusher, nil)
				defer func() { close(block); svc.Wait() }()
				require.NoError(t, svc.Dispatch(context.Background(), eventFor(broadcast...)))
				ev := validEvent()
				ev.UserIDs = []uuid.UUID{sosUser}
				ev.Category = "SOS"

				require.NoError(t, svc.Dispatch(context.Background(), ev))

				select {
				case <-criticalSent:
				case <-time.After(2 * time.Second):
					assert.Fail(t, "critical push was blocked behind the non-critical broadcast")
				}
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

func TestGetUserNotifications(t *testing.T) {
	testCases := []struct {
		name               string
		groups             []string
		expectedTypes      []string
		expectedGroups     []string
		expectedValidation bool
	}{
		{
			name:           "should filter by the group types and label each item when groups are given",
			groups:         []string{"ASSEMBLIES", "VOTES"},
			expectedTypes:  []string{"ASSEMBLY", "VOTE"},
			expectedGroups: []string{"VOTES", "INTERCOM"},
		},
		{
			name:           "should not filter by type when no group is given",
			expectedGroups: []string{"VOTES", "INTERCOM"},
		},
		{
			name:               "should return a validation error when the group is unknown",
			groups:             []string{"NOPE"},
			expectedValidation: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepo()
			svc := newTestService(repo, nil, nil, nil)

			out, err := svc.GetUserNotifications(context.Background(), uuid.New(), uuid.New(), InboxQuery{Groups: tc.groups})

			if tc.expectedValidation {
				assert.True(t, apperr.IsValidation(err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.expectedTypes, repo.gotTypes)
			require.Len(t, out, len(tc.expectedGroups))
			for i, group := range tc.expectedGroups {
				assert.Equal(t, group, out[i].Group)
			}
		})
	}
}

type fakeRepo struct {
	Repository

	mu         sync.Mutex
	created    []NewNotifications
	processed  map[string]bool
	deliveries map[uuid.UUID]string
	createErr  error
	gotTypes   []string
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{processed: map[string]bool{}, deliveries: map[uuid.UUID]string{}}
}

func (f *fakeRepo) CreateNotifications(_ context.Context, in NewNotifications) ([]*Notification, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.processed[in.EventID] {
		return nil, ErrDuplicateEvent
	}
	f.processed[in.EventID] = true
	f.created = append(f.created, in)
	out := make([]*Notification, 0, len(in.UserIDs))
	for _, id := range in.UserIDs {
		out = append(out, &Notification{ID: uuid.New(), UserID: id, Type: in.Type, DeliveryStatus: DeliveryStatusInboxOnly})
	}
	return out, nil
}

func (f *fakeRepo) GetUserNotifications(_ context.Context, _, _ uuid.UUID, _ bool, types []string, _ int) ([]*Notification, error) {
	f.gotTypes = types
	return []*Notification{{Type: "VOTE"}, {Type: "CALL"}}, nil
}

func (f *fakeRepo) UpdateDelivery(_ context.Context, id uuid.UUID, status string, _ *time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deliveries[id] = status
	return nil
}

type fakeTokens struct {
	mu      sync.Mutex
	byUser  map[uuid.UUID][]string
	deleted []string
}

func (f *fakeTokens) TokensByUserIDs(context.Context, []uuid.UUID) (map[uuid.UUID][]string, error) {
	return f.byUser, nil
}

func (f *fakeTokens) DeleteTokens(_ context.Context, tokens []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, tokens...)
	return nil
}

type fakePusher struct {
	mu     sync.Mutex
	sent   []push.Message
	result func(push.Message) (push.Result, error)
}

func (f *fakePusher) Send(_ context.Context, msg push.Message) (push.Result, error) {
	f.mu.Lock()
	f.sent = append(f.sent, msg)
	f.mu.Unlock()
	if f.result != nil {
		return f.result(msg)
	}
	return push.Result{}, nil
}

type mutedChecker map[uuid.UUID]bool

func (m mutedChecker) FilterRecipients(_ context.Context, userIDs []uuid.UUID, _ string) []uuid.UUID {
	out := []uuid.UUID{}
	for _, id := range userIDs {
		if !m[id] {
			out = append(out, id)
		}
	}
	return out
}

func newTestService(repo *fakeRepo, tokens TokenStore, pusher push.Sender, checker DeliveryChecker) Service {
	return NewService(repo, tokens, pusher, checker, slog.New(slog.DiscardHandler))
}

func validEvent() DispatchInput {
	complexID := uuid.New()
	return DispatchInput{
		EventID: uuid.NewString(), Source: "control-de-accesos", ComplexID: &complexID,
		UserIDs: []uuid.UUID{uuid.New()}, Category: "ACCESS",
		Title: "Visitante en portería", Body: "Juan Pérez está en la entrada",
	}
}

func eventFor(userIDs ...uuid.UUID) DispatchInput {
	ev := validEvent()
	ev.UserIDs = userIDs
	return ev
}

func values(m map[uuid.UUID]string) []string { return slices.Collect(maps.Values(m)) }
