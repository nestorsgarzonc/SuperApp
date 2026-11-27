package accesslog

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// Caso AL-E1..E5 · validaciones existentes
// Técnica: Partición en clases de equivalencia, Tabla de decisión, Transición de estados.
// Debe hacer / esperado: sin cambio
func TestCreateRequestValidate_ALE1(t *testing.T) {
	now := time.Now()
	future := now.Add(time.Hour)
	old := now.Add(-8 * 24 * time.Hour)
	recent := now.Add(-2 * time.Hour)

	testCases := []struct {
		name          string
		mutate        func(*CreateRequest)
		expectedField string // "" = must be valid
	}{
		{
			name:   "should be valid when it is a regular entry",
			mutate: func(r *CreateRequest) {},
		},
		{
			name:   "should be valid when it is a regular exit",
			mutate: func(r *CreateRequest) { r.Movement = MovementExit },
		},
		{
			name:   "should be valid when it is a denied attempt",
			mutate: func(r *CreateRequest) { r.Movement = MovementAttempt; r.Result = ResultDenied },
		},
		{
			name:   "should be valid when an offline timestamp is backdated within the window",
			mutate: func(r *CreateRequest) { r.OccurredAt = &recent },
		},
		{
			name:          "should fail on client_id when it is missing",
			mutate:        func(r *CreateRequest) { r.ClientID = uuid.Nil },
			expectedField: "client_id",
		},
		{
			name:          "should fail on movement when it is unknown",
			mutate:        func(r *CreateRequest) { r.Movement = "IN" },
			expectedField: "movement",
		},
		{
			name:          "should fail on result when it is unknown",
			mutate:        func(r *CreateRequest) { r.Result = "OK" },
			expectedField: "result",
		},
		{
			name:          "should fail on result when an attempt is authorized",
			mutate:        func(r *CreateRequest) { r.Movement = MovementAttempt },
			expectedField: "result",
		},
		{
			name:          "should fail on result when an entry is denied",
			mutate:        func(r *CreateRequest) { r.Result = ResultDenied },
			expectedField: "result",
		},
		{
			name:          "should fail on visitor_name when it is blank",
			mutate:        func(r *CreateRequest) { r.VisitorName = "  " },
			expectedField: "visitor_name",
		},
		{
			name:          "should fail on unit_label when it is blank",
			mutate:        func(r *CreateRequest) { r.UnitLabel = "" },
			expectedField: "unit_label",
		},
		{
			name:          "should fail on visitor_name when it is not valid utf-8",
			mutate:        func(r *CreateRequest) { r.VisitorName = "Juan P\xe9rez" },
			expectedField: "visitor_name",
		},
		{
			name:          "should fail on occurred_at when the timestamp is in the future",
			mutate:        func(r *CreateRequest) { r.OccurredAt = &future },
			expectedField: "occurred_at",
		},
		{
			name:          "should fail on occurred_at when the timestamp is too old",
			mutate:        func(r *CreateRequest) { r.OccurredAt = &old },
			expectedField: "occurred_at",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := validReq()
			tc.mutate(&r)

			errs := r.validate(now)

			if tc.expectedField == "" {
				assert.Empty(t, errs)
				return
			}
			assert.NotEmpty(t, errs[tc.expectedField])
		})
	}
}

// Caso AL-E1..E5 · validaciones existentes
// Técnica: Partición en clases de equivalencia, Tabla de decisión, Transición de estados.
// Debe hacer / esperado: sin cambio
func TestListFilterValidate_ALE2(t *testing.T) {
	a := time.Now()
	b := a.Add(time.Hour)

	testCases := []struct {
		name          string
		filter        ListFilter
		expectedField string // "" = must be valid
	}{
		{
			name:   "should be valid when the range is ordered and the movement is known",
			filter: ListFilter{From: &a, To: &b, Movement: MovementExit},
		},
		{
			name:          "should fail on to when it is not after from",
			filter:        ListFilter{From: &b, To: &a},
			expectedField: "to",
		},
		{
			name:          "should fail on movement when it is unknown",
			filter:        ListFilter{Movement: "X"},
			expectedField: "movement",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := tc.filter.validate()

			if tc.expectedField == "" {
				assert.Empty(t, errs)
				return
			}
			assert.NotEmpty(t, errs[tc.expectedField])
		})
	}
}

func validReq() CreateRequest {
	return CreateRequest{
		ClientID: uuid.New(), Movement: MovementEntry, Result: ResultAuthorized,
		VisitorName: "Juan Pérez", UnitLabel: "Torre 3, Apto 502",
	}
}
