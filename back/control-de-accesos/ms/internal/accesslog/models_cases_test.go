package accesslog

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestCreateRequestValidate_AL02(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	testCases := []struct {
		name     string
		movement string
		result   string
		valid    bool
	}{
		{
			name:     "should be valid when an entry is authorized",
			movement: MovementEntry,
			result:   ResultAuthorized,
			valid:    true,
		},
		{
			name:     "should fail on result when an entry is denied",
			movement: MovementEntry,
			result:   ResultDenied,
		},
		{
			name:     "should be valid when an exit is authorized",
			movement: MovementExit,
			result:   ResultAuthorized,
			valid:    true,
		},
		{
			name:     "should fail on result when an exit is denied",
			movement: MovementExit,
			result:   ResultDenied,
		},
		{
			name:     "should fail on result when an attempt is authorized",
			movement: MovementAttempt,
			result:   ResultAuthorized,
		},
		{
			name:     "should be valid when an attempt is denied",
			movement: MovementAttempt,
			result:   ResultDenied,
			valid:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := validReq()
			r.Movement, r.Result = tc.movement, tc.result

			errs := r.validate(now)

			if tc.valid {
				assert.Empty(t, errs)
				return
			}
			assert.Len(t, errs, 1)
			assert.Len(t, errs["result"], 1)
		})
	}
}

func TestCreateRequestValidate_AL03(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	setters := map[string]func(r *CreateRequest, v string){
		"visitor_name": func(r *CreateRequest, v string) { r.VisitorName = v },
		"unit_label":   func(r *CreateRequest, v string) { r.UnitLabel = v },
		"visitor_type": func(r *CreateRequest, v string) { r.VisitorType = &v },
		"vehicle":      func(r *CreateRequest, v string) { r.Vehicle = &v },
	}
	testCases := []struct {
		name  string
		field string
		bytes int
		valid bool
	}{
		{
			name:  "should be valid when visitor_name has 200 bytes",
			field: "visitor_name",
			bytes: 200,
			valid: true,
		},
		{
			name:  "should fail only on visitor_name when it has 201 bytes",
			field: "visitor_name",
			bytes: 201,
		},
		{
			name:  "should be valid when unit_label has 200 bytes",
			field: "unit_label",
			bytes: 200,
			valid: true,
		},
		{
			name:  "should fail only on unit_label when it has 201 bytes",
			field: "unit_label",
			bytes: 201,
		},
		{
			name:  "should be valid when visitor_type has 200 bytes",
			field: "visitor_type",
			bytes: 200,
			valid: true,
		},
		{
			name:  "should fail only on visitor_type when it has 201 bytes",
			field: "visitor_type",
			bytes: 201,
		},
		{
			name:  "should be valid when vehicle has 200 bytes",
			field: "vehicle",
			bytes: 200,
			valid: true,
		},
		{
			name:  "should fail only on vehicle when it has 201 bytes",
			field: "vehicle",
			bytes: 201,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := validReq()
			setters[tc.field](&r, strings.Repeat("a", tc.bytes))

			errs := r.validate(now)

			if tc.valid {
				assert.Empty(t, errs)
				return
			}
			assert.Len(t, errs, 1)
			assert.Len(t, errs[tc.field], 1)
		})
	}
}

func TestCreateRequestValidate_AL03c(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	bad := "ab\xff"
	testCases := []struct {
		name           string
		expectedFields []string
	}{
		{
			name:           "should fail on visitor_type and vehicle when both optionals are not valid utf-8",
			expectedFields: []string{"visitor_type", "vehicle"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := validReq()
			r.VisitorType = &bad
			r.Vehicle = &bad

			errs := r.validate(now)

			for _, field := range tc.expectedFields {
				assert.NotEmpty(t, errs[field], field)
			}
		})
	}
}

func TestCheckTransition_AL04(t *testing.T) {
	testCases := []struct {
		name            string
		last            string
		want            string
		expectedErr     error
		expectedStatus  string // estado derivado de `last`
		expectedMsgPart string
	}{
		{
			name:           "should allow an entry when there is no last movement",
			last:           "",
			want:           MovementEntry,
			expectedStatus: StatusUnknown,
		},
		{
			name:           "should allow an exit when there is no last movement",
			last:           "",
			want:           MovementExit,
			expectedStatus: StatusUnknown,
		},
		{
			name:            "should return ErrAlreadyInside when entering after an entry",
			last:            MovementEntry,
			want:            MovementEntry,
			expectedErr:     ErrAlreadyInside,
			expectedStatus:  StatusInside,
			expectedMsgPart: "inside",
		},
		{
			name:           "should allow an exit when the last movement was an entry",
			last:           MovementEntry,
			want:           MovementExit,
			expectedStatus: StatusInside,
		},
		{
			name:           "should allow an entry when the last movement was an exit",
			last:           MovementExit,
			want:           MovementEntry,
			expectedStatus: StatusOutside,
		},
		{
			name:            "should return ErrAlreadyOutside when exiting after an exit",
			last:            MovementExit,
			want:            MovementExit,
			expectedErr:     ErrAlreadyOutside,
			expectedStatus:  StatusOutside,
			expectedMsgPart: "outside",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkTransition(tc.last, tc.want)

			assert.ErrorIs(t, err, tc.expectedErr)
			if tc.expectedMsgPart != "" {
				assert.ErrorContains(t, err, tc.expectedMsgPart)
			}
			assert.Equal(t, tc.expectedStatus, statusFrom(tc.last))
		})
	}
}
