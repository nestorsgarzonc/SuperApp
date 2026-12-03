package accesslog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"controldeaccesos/internal/audit"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResidentMovement_AL08a(t *testing.T) {
	testCases := []struct {
		name           string
		err            error
		expectedStatus int
		expectedCode   string
		expectedAudit  string // "" = no debe auditar
	}{
		{
			name:           "should return 409 RES_002 and audit DENIED when the resident is already inside",
			err:            ErrAlreadyInside,
			expectedStatus: http.StatusConflict,
			expectedCode:   "RES_002",
			expectedAudit:  "resident_movement.entry",
		},
		{
			name:           "should return 409 RES_002 and audit DENIED when the resident is already outside",
			err:            ErrAlreadyOutside,
			expectedStatus: http.StatusConflict,
			expectedCode:   "RES_002",
			expectedAudit:  "resident_movement.entry",
		},
		{
			name:           "should return 409 RES_002 without auditing when the client_id is taken",
			err:            ErrClientIDTaken,
			expectedStatus: http.StatusConflict,
			expectedCode:   "RES_002",
			expectedAudit:  "",
		},
		{
			name:           "should return 403 PERM_001 without auditing when the user is not a resident",
			err:            ErrNotResident,
			expectedStatus: http.StatusForbidden,
			expectedCode:   "PERM_001",
			expectedAudit:  "",
		},
		{
			name:           "should return 500 SYS_001 without auditing when the database fails",
			err:            errors.New("pq: deadlock"),
			expectedStatus: http.StatusInternalServerError,
			expectedCode:   "SYS_001",
			expectedAudit:  "",
		},
		{
			name:           "should return 409 RES_002 and audit DENIED when the error is wrapped",
			err:            fmt.Errorf("tx: %w", ErrAlreadyInside),
			expectedStatus: http.StatusConflict,
			expectedCode:   "RES_002",
			expectedAudit:  "resident_movement.entry",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.residentErr = tc.err

			rec := f.do(t, f.ctx(), f.h.ResidentMovement, http.MethodPost, "/x", residentBody(MovementEntry))

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			assert.Equal(t, tc.expectedCode, decode(t, rec).Error.Code)
			if tc.expectedAudit == "" {
				assert.Empty(t, f.aud.All(), "no debia auditar")
				return
			}
			require.Len(t, f.aud.All(), 1)
			e := f.aud.All()[0]
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, tc.expectedAudit, e.Action)
			assert.Nil(t, e.ResourceID)
			assert.NotEmpty(t, e.Reason)
		})
	}
}

func TestResidentMovement_AL08b(t *testing.T) {
	testCases := []struct {
		name           string
		movement       string
		created        bool
		expectedStatus int
		expectedAction string // "" = no debe auditar
	}{
		{
			name:           "should return 201 and audit ALLOWED when the movement is new",
			movement:       MovementExit,
			created:        true,
			expectedStatus: http.StatusCreated,
			expectedAction: "resident_movement.exit",
		},
		{
			name:           "should return 200 without auditing when the movement is repeated",
			movement:       MovementEntry,
			created:        false,
			expectedStatus: http.StatusOK,
			expectedAction: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.residentLog, f.repo.residentNew = sampleLog(tc.movement, ResultAuthorized), tc.created

			rec := f.do(t, f.ctx(), f.h.ResidentMovement, http.MethodPost, "/x", residentBody(tc.movement))

			require.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			if tc.expectedAction == "" {
				assert.Empty(t, f.aud.All())
				return
			}
			require.Len(t, f.aud.All(), 1)
			e := f.aud.All()[0]
			assert.Equal(t, audit.ResultAllowed, e.Result)
			assert.Equal(t, tc.expectedAction, e.Action)
			require.NotNil(t, e.ResourceID)
			assert.Equal(t, f.repo.residentLog.ID, *e.ResourceID)
			assert.Empty(t, e.Reason)
			assert.Equal(t, f.userID, f.repo.gotResidentID)
			assert.Equal(t, f.complexID, f.repo.gotComplexID)
			assert.Equal(t, tc.movement, f.repo.gotResidentRq.Movement)
		})
	}
}

func TestResidentMovement_AL08c(t *testing.T) {
	f := newFixture()
	testCases := []struct {
		name           string
		ctx            context.Context
		body           any
		expectedStatus int
	}{
		{
			name:           "should return 422 when the complex is missing",
			ctx:            context.Background(),
			body:           residentBody(MovementEntry),
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:           "should return 401 when the user is missing",
			ctx:            ctxSoloComplejo(f),
			body:           residentBody(MovementEntry),
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "should return 400 when the json is malformed",
			ctx:            f.ctx(),
			body:           "{",
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "should return 422 when the movement is ATTEMPT",
			ctx:            f.ctx(),
			body:           residentBody(MovementAttempt),
			expectedStatus: http.StatusUnprocessableEntity,
		},
		{
			name:           "should return 422 when the client_id is missing",
			ctx:            f.ctx(),
			body:           map[string]any{"movement": "ENTRY"},
			expectedStatus: http.StatusUnprocessableEntity,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.do(t, tc.ctx, f.h.ResidentMovement, http.MethodPost, "/x", tc.body)

			assert.Equal(t, tc.expectedStatus, rec.Code, rec.Body.String())
			assert.Zero(t, f.repo.residentCalls, "no debia llamarse al repo")
			assert.Empty(t, f.aud.All(), "no debia auditar")
		})
	}
}

func TestResidentMovement_AL08d(t *testing.T) {
	testCases := []struct {
		name             string
		setup            func(f *fixture, logs *logSpy)
		repoErr          error
		movement         string
		expectedStatus   int
		expectedLogCount int
	}{
		{
			name:             "should keep the 409 response when there is no auditor",
			setup:            func(f *fixture, _ *logSpy) { f.h.auditor = nil },
			repoErr:          ErrAlreadyOutside,
			movement:         MovementExit,
			expectedStatus:   http.StatusConflict,
			expectedLogCount: 0,
		},
		{
			name: "should keep the 201 response and log the failure when the audit write fails",
			setup: func(f *fixture, logs *logSpy) {
				f.aud.Err = errors.New("db caida")
				f.h.logger = slog.New(logs)
			},
			movement:         MovementEntry,
			expectedStatus:   http.StatusCreated,
			expectedLogCount: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			logs := &logSpy{}
			tc.setup(f, logs)
			f.repo.residentErr = tc.repoErr
			f.repo.residentLog, f.repo.residentNew = sampleLog(tc.movement, ResultAuthorized), true

			rec := f.do(t, f.ctx(), f.h.ResidentMovement, http.MethodPost, "/x", residentBody(tc.movement))

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Len(t, logs.msgs, tc.expectedLogCount, "debia registrar el fallo de auditoria")
		})
	}
}

func TestResidentMe_AL09a(t *testing.T) {
	testCases := []struct {
		name          string
		query         string
		valid         bool
		expectedLimit int
	}{
		{
			name:          "should use limit 20 when no limit is given",
			query:         "",
			valid:         true,
			expectedLimit: 20,
		},
		{
			name:          "should return 422 when limit is 0",
			query:         "?limit=0",
			expectedLimit: 0,
		},
		{
			name:          "should accept limit 1 when it is the lower bound",
			query:         "?limit=1",
			valid:         true,
			expectedLimit: 1,
		},
		{
			name:          "should accept limit 100 when it is the upper bound",
			query:         "?limit=100",
			valid:         true,
			expectedLimit: 100,
		},
		{
			name:          "should return 422 when limit is 101",
			query:         "?limit=101",
			expectedLimit: 0,
		},
		{
			name:          "should return 422 when limit is not a number",
			query:         "?limit=abc",
			expectedLimit: 0,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()

			rec := f.do(t, f.ctx(), f.h.ResidentMe, http.MethodGet, "/x"+tc.query, nil)

			if tc.valid {
				assert.Equal(t, http.StatusOK, rec.Code)
				assert.Equal(t, 1, f.repo.historyCalls)
				assert.Equal(t, tc.expectedLimit, f.repo.gotLimit)
				assert.Equal(t, f.userID, f.repo.gotResidentID, "solo debe consultar al propio usuario del contexto")
				return
			}
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Zero(t, f.repo.historyCalls)
		})
	}
}

func TestResidentMe_AL09b(t *testing.T) {
	lastEntry := sampleLog(MovementEntry, ResultAuthorized)
	lastEntry.OccurredAt = t0.Add(-time.Hour)
	testCases := []struct {
		name              string
		history           []*AccessLog
		expectedStatus    string
		expectedSince     *time.Time
		expectedMovements int
	}{
		{
			name:              "should be UNKNOWN without since when there is no history",
			expectedStatus:    StatusUnknown,
			expectedSince:     nil,
			expectedMovements: 0,
		},
		{
			name:              "should be INSIDE since the last entry when the last movement is an entry",
			history:           []*AccessLog{lastEntry, sampleLog(MovementExit, ResultAuthorized)},
			expectedStatus:    StatusInside,
			expectedSince:     &lastEntry.OccurredAt,
			expectedMovements: 2,
		},
		{
			name:              "should be OUTSIDE when the last movement is an exit",
			history:           []*AccessLog{sampleLog(MovementExit, ResultAuthorized)},
			expectedStatus:    StatusOutside,
			expectedSince:     &t0,
			expectedMovements: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.historyOut = tc.history

			rec := f.do(t, f.ctx(), f.h.ResidentMe, http.MethodGet, "/x", nil)

			require.Equal(t, http.StatusOK, rec.Code)
			var got struct {
				Status    string       `json:"status"`
				Since     *time.Time   `json:"since"`
				Movements []*AccessLog `json:"movements"`
			}
			require.NoError(t, json.Unmarshal(decode(t, rec).Data, &got))
			assert.Equal(t, tc.expectedStatus, got.Status)
			if tc.expectedSince == nil {
				assert.Nil(t, got.Since)
			} else {
				require.NotNil(t, got.Since)
				assert.True(t, got.Since.Equal(*tc.expectedSince))
			}
			assert.Len(t, got.Movements, tc.expectedMovements)
		})
	}
}

func TestResidentMe_AL09c(t *testing.T) {
	testCases := []struct {
		name              string
		ctx               func(f *fixture) context.Context
		repoErr           error
		expectedStatus    int
		expectedRepoCalls int
	}{
		{
			name:              "should return 422 without calling the repository when the complex is missing",
			ctx:               func(*fixture) context.Context { return context.Background() },
			expectedStatus:    http.StatusUnprocessableEntity,
			expectedRepoCalls: 0,
		},
		{
			name:              "should return 401 without calling the repository when the user is missing",
			ctx:               ctxSoloComplejo,
			expectedStatus:    http.StatusUnauthorized,
			expectedRepoCalls: 0,
		},
		{
			name:              "should return 500 when the repository fails",
			ctx:               func(f *fixture) context.Context { return f.ctx() },
			repoErr:           errors.New("boom"),
			expectedStatus:    http.StatusInternalServerError,
			expectedRepoCalls: 1,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.historyErr = tc.repoErr

			rec := f.do(t, tc.ctx(f), f.h.ResidentMe, http.MethodGet, "/x", nil)

			assert.Equal(t, tc.expectedStatus, rec.Code)
			assert.Equal(t, tc.expectedRepoCalls, f.repo.historyCalls)
		})
	}
}

func TestPresence_AL09d(t *testing.T) {
	testCases := []struct {
		name           string
		ctx            func(f *fixture) context.Context
		repoErr        error
		expectedStatus int
		expectedNames  []string
	}{
		{
			name:           "should return the presence list of the complex when the request is valid",
			ctx:            func(f *fixture) context.Context { return f.ctx() },
			expectedStatus: http.StatusOK,
			expectedNames:  []string{"Ana"},
		},
		{
			name:           "should return 422 when the complex is missing",
			ctx:            func(*fixture) context.Context { return context.Background() },
			expectedStatus: http.StatusUnprocessableEntity,
			expectedNames:  nil,
		},
		{
			name:           "should return 500 when the repository fails",
			ctx:            func(f *fixture) context.Context { return f.ctx() },
			repoErr:        errors.New("boom"),
			expectedStatus: http.StatusInternalServerError,
			expectedNames:  nil,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			f.repo.presenceOut = []*Presence{{UserID: uuid.New(), Name: "Ana", UnitLabel: "A-101", Since: t0}}
			f.repo.presenceErr = tc.repoErr

			rec := f.do(t, tc.ctx(f), f.h.Presence, http.MethodGet, "/x", nil)

			require.Equal(t, tc.expectedStatus, rec.Code)
			if tc.expectedNames == nil {
				return
			}
			assert.Equal(t, f.complexID, f.repo.gotComplexID)
			var got []Presence
			require.NoError(t, json.Unmarshal(decode(t, rec).Data, &got))
			require.Len(t, got, len(tc.expectedNames))
			for i, name := range tc.expectedNames {
				assert.Equal(t, name, got[i].Name)
			}
		})
	}
}

func residentBody(movement string) map[string]any {
	return map[string]any{"client_id": uuid.New().String(), "movement": movement}
}

func ctxSoloComplejo(f *fixture) context.Context {
	return context.WithValue(context.Background(), complexKey(), f.complexID.String())
}
