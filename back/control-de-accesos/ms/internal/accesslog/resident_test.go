package accesslog

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// Caso AL-E1..E5 · validaciones existentes
// Técnica: Partición en clases de equivalencia, Tabla de decisión, Transición de estados.
// Debe hacer / esperado: sin cambio
func TestCheckTransition_ALE3(t *testing.T) {
	testCases := []struct {
		name        string
		last        string
		want        string
		expectedErr error
	}{
		{
			name: "should allow an entry when it is the first movement",
			last: "",
			want: MovementEntry,
		},
		{
			name: "should allow an exit when it is the first movement",
			last: "",
			want: MovementExit,
		},
		{
			name: "should allow an entry when the last movement was an exit",
			last: MovementExit,
			want: MovementEntry,
		},
		{
			name: "should allow an exit when the last movement was an entry",
			last: MovementEntry,
			want: MovementExit,
		},
		{
			name:        "should return ErrAlreadyInside when entering while inside",
			last:        MovementEntry,
			want:        MovementEntry,
			expectedErr: ErrAlreadyInside,
		},
		{
			name:        "should return ErrAlreadyOutside when exiting while outside",
			last:        MovementExit,
			want:        MovementExit,
			expectedErr: ErrAlreadyOutside,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkTransition(tc.last, tc.want)

			assert.ErrorIs(t, err, tc.expectedErr)
		})
	}
}

// Caso AL-E1..E5 · validaciones existentes
// Técnica: Partición en clases de equivalencia, Tabla de decisión, Transición de estados.
// Debe hacer / esperado: sin cambio
func TestStatusFrom_ALE4(t *testing.T) {
	testCases := []struct {
		name     string
		last     string
		expected string
	}{
		{
			name:     "should return unknown when there is no last movement",
			last:     "",
			expected: StatusUnknown,
		},
		{
			name:     "should return inside when the last movement is an entry",
			last:     MovementEntry,
			expected: StatusInside,
		},
		{
			name:     "should return outside when the last movement is an exit",
			last:     MovementExit,
			expected: StatusOutside,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := statusFrom(tc.last)

			assert.Equal(t, tc.expected, got)
		})
	}
}

// Caso AL-E1..E5 · validaciones existentes
// Técnica: Partición en clases de equivalencia, Tabla de decisión, Transición de estados.
// Debe hacer / esperado: sin cambio
func TestResidentMovementRequestValidate_ALE5(t *testing.T) {
	testCases := []struct {
		name          string
		request       ResidentMovementRequest
		expectedField string // "" = must be valid
	}{
		{
			name:    "should be valid when client_id is set and the movement is an entry",
			request: ResidentMovementRequest{ClientID: uuid.New(), Movement: MovementEntry},
		},
		{
			name:          "should fail on client_id when it is missing",
			request:       ResidentMovementRequest{Movement: MovementExit},
			expectedField: "client_id",
		},
		{
			name:          "should fail on movement when it is empty",
			request:       ResidentMovementRequest{ClientID: uuid.New(), Movement: ""},
			expectedField: "movement",
		},
		{
			name:          "should fail on movement when a resident registers an ATTEMPT",
			request:       ResidentMovementRequest{ClientID: uuid.New(), Movement: MovementAttempt},
			expectedField: "movement",
		},
		{
			name:          "should fail on movement when it is IN",
			request:       ResidentMovementRequest{ClientID: uuid.New(), Movement: "IN"},
			expectedField: "movement",
		},
		{
			name:          "should fail on movement when it is lowercase",
			request:       ResidentMovementRequest{ClientID: uuid.New(), Movement: "entry"},
			expectedField: "movement",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := tc.request.validate()

			if tc.expectedField == "" {
				assert.Empty(t, errs)
				return
			}
			assert.NotEmpty(t, errs[tc.expectedField])
		})
	}
}
