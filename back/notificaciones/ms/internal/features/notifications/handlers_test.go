package notifications

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"superapp/notificaciones/internal/platform/apperr"
	"superapp/notificaciones/internal/platform/gatewayauth"
)

func TestHandler_Inbox(t *testing.T) {
	user, complex := uuid.New(), uuid.New()
	testCases := []struct {
		name           string
		caller         caller
		path           string
		svc            *fakeService
		expectedStatus int
		expectedNoLeak string
		assertService  func(t *testing.T, svc *fakeService, c caller)
	}{
		{
			name:           "should use the gateway identity and parse the query when the inbox is requested",
			caller:         caller{user: user, complex: complex},
			path:           "/users/me/notifications?unread=true&limit=10&group=ASSEMBLIES,VOTES",
			svc:            &fakeService{},
			expectedStatus: http.StatusOK,
			assertService: func(t *testing.T, svc *fakeService, c caller) {
				assert.Equal(t, c.user, svc.gotUser)
				assert.Equal(t, c.complex, svc.gotComplex)
				assert.True(t, svc.gotUnread)
				assert.Equal(t, 10, svc.gotLimit)
				assert.Equal(t, []string{"ASSEMBLIES", "VOTES"}, svc.gotGroups)
			},
			expectedNoLeak: "",
		},
		{
			name:           "should return 422 when the complex header is missing",
			caller:         caller{user: user},
			path:           "/users/me/notifications",
			svc:            &fakeService{},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedNoLeak: "",
		},
		{
			name:           "should return 500 without leaking the cause when the service fails internally",
			caller:         caller{user: user, complex: complex},
			path:           "/users/me/notifications",
			svc:            &fakeService{err: apperr.Internal(assertErr("pq: relation \"notifications\" does not exist"))},
			expectedStatus: http.StatusInternalServerError,
			expectedNoLeak: "relation",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, body := tc.caller.do(t, newRouter(tc.svc), http.MethodGet, tc.path, "")

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedStatus == http.StatusOK {
				assert.Equal(t, true, body["success"])
			}
			if tc.expectedNoLeak != "" {
				assert.NotContains(t, rec.Body.String(), tc.expectedNoLeak)
			}
			if tc.assertService != nil {
				tc.assertService(t, tc.svc, tc.caller)
			}
		})
	}
}

func TestHandler_MarkAsRead(t *testing.T) {
	testCases := []struct {
		name           string
		id             string
		svc            *fakeService
		expectedStatus int
	}{
		{
			name:           "should return 422 when the notification id is not a uuid",
			id:             "not-a-uuid",
			svc:            &fakeService{},
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:           "should return 204 when the notification is marked as read",
			id:             uuid.NewString(),
			svc:            &fakeService{},
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "should return 404 when the notification does not exist",
			id:             uuid.NewString(),
			svc:            &fakeService{err: apperr.NotFound("Notification", "x")},
			expectedStatus: http.StatusNotFound,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := caller{user: uuid.New(), complex: uuid.New()}

			rec, _ := c.do(t, newRouter(tc.svc), http.MethodPatch, "/notifications/"+tc.id+"/read", "")

			assert.Equal(t, tc.expectedStatus, rec.Code)
		})
	}
}

func TestHandler_Dispatch(t *testing.T) {
	user := uuid.New()
	testCases := []struct {
		name           string
		body           string
		svc            *dispatchService
		expectedStatus int
		expectedInput  *DispatchInput
	}{
		{
			name:           "should accept the event and map it to the dispatch input when the body is valid",
			body:           `{"event_id":"evt-1","source":"control-de-accesos","user_ids":["` + user.String() + `"],"category":"VISITOR","title":"t","body":"b"}`,
			svc:            &dispatchService{},
			expectedStatus: http.StatusAccepted,
			expectedInput:  &DispatchInput{EventID: "evt-1", UserIDs: []uuid.UUID{user}, Category: "VISITOR"},
		},
		{
			name:           "should return 422 when the body is not json",
			body:           `{not json`,
			svc:            &dispatchService{},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedInput:  nil,
		},
		{
			name:           "should return 422 when the service rejects the category",
			body:           `{}`,
			svc:            &dispatchService{err: apperr.Field("category", "Unknown category")},
			expectedStatus: http.StatusUnprocessableEntity,
			expectedInput:  nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postInternal(t, tc.svc, tc.body)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedInput != nil {
				assert.Equal(t, tc.expectedInput.EventID, tc.svc.got.EventID)
				assert.Equal(t, tc.expectedInput.UserIDs, tc.svc.got.UserIDs)
				assert.Equal(t, tc.expectedInput.Category, tc.svc.got.Category)
			}
		})
	}
}

type fakeService struct {
	Service

	gotComplex, gotUser uuid.UUID
	gotLimit            int
	gotUnread           bool
	gotGroups           []string
	err                 error
}

func (f *fakeService) GetUserNotifications(_ context.Context, complexID, userID uuid.UUID, q InboxQuery) ([]*Notification, error) {
	f.gotComplex, f.gotUser, f.gotUnread, f.gotLimit, f.gotGroups = complexID, userID, q.UnreadOnly, q.Limit, q.Groups
	return []*Notification{}, f.err
}

func (f *fakeService) MarkAsRead(_ context.Context, _, complexID, userID uuid.UUID) error {
	f.gotComplex, f.gotUser = complexID, userID
	return f.err
}

func newRouter(svc Service) http.Handler {
	r := chi.NewRouter()
	r.Use(gatewayauth.Middleware("", gatewayauth.Unverified{}))
	RegisterRoutes(r, NewHandler(svc, slog.New(slog.DiscardHandler)))
	return r
}

type caller struct {
	user, complex uuid.UUID
}

func (c caller) do(t *testing.T, h http.Handler, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(gatewayauth.HeaderUserID, c.user.String())
	if c.complex != uuid.Nil {
		req.Header.Set(gatewayauth.HeaderComplexID, c.complex.String())
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	}
	return rec, out
}

type assertErr string

func (e assertErr) Error() string { return string(e) }

type dispatchService struct {
	Service
	got DispatchInput
	err error
}

func (d *dispatchService) Dispatch(_ context.Context, in DispatchInput) error {
	d.got = in
	return d.err
}

func postInternal(t *testing.T, svc Service, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	RegisterInternalRoutes(r, NewHandler(svc, slog.New(slog.DiscardHandler)))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/notifications", strings.NewReader(body)))
	return rec
}
