package errors

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Caso ER-01 · Un cuerpo mayor al límite se rechaza.
// Entrada: Cuerpo que excede el límite
// Debe hacer / esperado: 413
func TestER01_OversizedBodyIsRejectedWith413(t *testing.T) {
	testCases := []struct {
		name           string
		body           string
		expectedStatus int
	}{
		{
			name:           "should return 413 when the body exceeds the limit",
			body:           `{"name":"` + strings.Repeat("x", int(MaxRequestBodyBytes)+10) + `"}`,
			expectedStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err, status := decode(t, tc.body)

			assert.Error(t, err)
			assert.Equal(t, tc.expectedStatus, status)
		})
	}
}

// Caso ER-02 · Un cuerpo normal pasa y uno mal formado se rechaza con 400.
// Entrada: Cuerpo válido y JSON mal formado
// Debe hacer / esperado: Válido: pasa; mal formado: 400
func TestER02_NormalAndMalformedBodies(t *testing.T) {
	testCases := []struct {
		name           string
		body           string
		expectedErr    bool
		expectedStatus int
	}{
		{
			name: "should decode the body when it is a normal JSON object",
			body: `{"name":"Ana"}`,
		},
		{
			name:           "should return 400 when the JSON is malformed",
			body:           `{"name":`,
			expectedErr:    true,
			expectedStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err, status := decode(t, tc.body)

			if tc.expectedErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tc.expectedStatus, status)
		})
	}
}

func decode(t *testing.T, body string) (error, int) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	var dst struct {
		Name string `json:"name"`
	}
	err := DecodeJSONLenient(rec, req, &dst)
	if err != nil {
		return err, Wrap(err).HTTPStatus()
	}
	return nil, 0
}
