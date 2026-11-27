package access

// C3 — validate() de las 4 solicitudes, validateDateWindow y checkMaxLen.
// Funciones puras; el único no determinismo es time.Now() en validateDateWindow:
// se usan fechas relativas con margen (+-1 min como mínimo), sin reloj inyectado.

import (
	"controldeaccesos/internal/testutil"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// Caso MV-00 · requests base válidos (precondición)
// Técnica: Partición en clases de equivalencia.
// Entrada: los 4
// Debe hacer / esperado: sin errores
func TestValidate_MV00(t *testing.T) {
	testCases := []struct {
		name     string
		validate func() map[string][]string
	}{
		{
			name:     "should have no errors when the base AccessGrant request is used",
			validate: func() map[string][]string { return okAG().validate() },
		},
		{
			name:     "should have no errors when the base PreAuth request is used",
			validate: func() map[string][]string { return okPA().validate() },
		},
		{
			name:     "should have no errors when the base QRCode request is used",
			validate: func() map[string][]string { return okQR().validate() },
		},
		{
			name:     "should have no errors when the base Batch request is used",
			validate: func() map[string][]string { return okBatch().validate() },
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := tc.validate()

			assert.Empty(t, errs)
		})
	}
}

// Caso MV-01 · Quantity
// Técnica: Valores límite.
// Entrada: −1, 0, 1, 100, 101
// Debe hacer / esperado: error / error / ok / ok / error ("between 1 and 100")
func TestValidate_MV01(t *testing.T) {
	testCases := []struct {
		name        string
		quantity    int
		expectedErr bool
	}{
		{
			name:        "MV-01a should fail when the quantity is -1",
			quantity:    -1,
			expectedErr: true,
		},
		{
			name:        "MV-01b should fail when the quantity is 0",
			quantity:    0,
			expectedErr: true,
		},
		{
			name:     "MV-01c should pass when the quantity is 1",
			quantity: 1,
		},
		{
			name:     "MV-01d should pass when the quantity is 100",
			quantity: 100,
		},
		{
			name:        "MV-01e should fail when the quantity is 101",
			quantity:    101,
			expectedErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := okBatch()
			r.Quantity = tc.quantity

			errs := r.validate()

			assertField(t, errs, "quantity", tc.expectedErr, "between 1 and 100")
		})
	}
}

// Caso MV-02 · visitor_name
// Técnica: Valores límite.
// Entrada: 200/201 bytes en AccessGrant, PreAuth, QRCode; vacío
// Debe hacer / esperado: ok / "at most 200"; vacío ⇒ "required"
func TestValidate_MV02(t *testing.T) {
	setName := map[string]func(name string) map[string][]string{
		"AccessGrant": func(n string) map[string][]string { r := okAG(); r.VisitorName = n; return r.validate() },
		"PreAuth":     func(n string) map[string][]string { r := okPA(); r.VisitorName = n; return r.validate() },
		"QRCode":      func(n string) map[string][]string { r := okQR(); r.VisitorName = &n; return r.validate() },
	}
	testCases := []struct {
		name        string
		request     string
		length      int
		expectedErr bool
		expectedMsg string
	}{
		{
			name:    "MV-02a should pass when the AccessGrant name has 200 bytes",
			request: "AccessGrant",
			length:  200,
		},
		{
			name:        "MV-02a should fail when the AccessGrant name has 201 bytes",
			request:     "AccessGrant",
			length:      201,
			expectedErr: true,
			expectedMsg: "at most 200",
		},
		{
			name:    "MV-02b should pass when the PreAuth name has 200 bytes",
			request: "PreAuth",
			length:  200,
		},
		{
			name:        "MV-02b should fail when the PreAuth name has 201 bytes",
			request:     "PreAuth",
			length:      201,
			expectedErr: true,
			expectedMsg: "at most 200",
		},
		{
			name:    "MV-02c should pass when the QRCode name has 200 bytes",
			request: "QRCode",
			length:  200,
		},
		{
			name:        "MV-02c should fail when the QRCode name has 201 bytes",
			request:     "QRCode",
			length:      201,
			expectedErr: true,
			expectedMsg: "at most 200",
		},
		{
			name:        "MV-02d should fail with required when the AccessGrant name is empty",
			request:     "AccessGrant",
			length:      0,
			expectedErr: true,
			expectedMsg: "required",
		},
		{
			name:        "MV-02d should fail with required when the PreAuth name is empty",
			request:     "PreAuth",
			length:      0,
			expectedErr: true,
			expectedMsg: "required",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := setName[tc.request](strings.Repeat("a", tc.length))

			assertField(t, errs, "visitor_name", tc.expectedErr, tc.expectedMsg)
		})
	}
}

// Caso MV-04 · cédula y detalles
// Técnica: Valores límite.
// Entrada: 50/51; 1000/1001
// Debe hacer / esperado: ok / error
func TestValidate_MV04(t *testing.T) {
	validate := map[string]func(v string) map[string][]string{
		"AccessGrant id": func(v string) map[string][]string { r := okAG(); r.VisitorIDNumber = &v; return r.validate() },
		"PreAuth id":     func(v string) map[string][]string { r := okPA(); r.VisitorIDNumber = v; return r.validate() },
		"AccessGrant details": func(v string) map[string][]string {
			r := okAG()
			r.Details = &v
			return r.validate()
		},
		"PreAuth details": func(v string) map[string][]string { r := okPA(); r.Details = &v; return r.validate() },
	}
	testCases := []struct {
		name        string
		target      string
		field       string
		fill        string
		length      int
		expectedErr bool
		expectedMsg string
	}{
		{
			name:   "MV-04a should pass when the AccessGrant id number has 50 chars",
			target: "AccessGrant id",
			field:  "visitor_id_number",
			fill:   "9",
			length: 50,
		},
		{
			name:        "MV-04a should fail when the AccessGrant id number has 51 chars",
			target:      "AccessGrant id",
			field:       "visitor_id_number",
			fill:        "9",
			length:      51,
			expectedErr: true,
			expectedMsg: "at most 50",
		},
		{
			name:   "MV-04b should pass when the PreAuth id number has 50 chars",
			target: "PreAuth id",
			field:  "visitor_id_number",
			fill:   "9",
			length: 50,
		},
		{
			name:        "MV-04b should fail when the PreAuth id number has 51 chars",
			target:      "PreAuth id",
			field:       "visitor_id_number",
			fill:        "9",
			length:      51,
			expectedErr: true,
			expectedMsg: "at most 50",
		},
		{
			name:   "MV-04c should pass when the AccessGrant details have 1000 chars",
			target: "AccessGrant details",
			field:  "details",
			fill:   "d",
			length: 1000,
		},
		{
			name:        "MV-04c should fail when the AccessGrant details have 1001 chars",
			target:      "AccessGrant details",
			field:       "details",
			fill:        "d",
			length:      1001,
			expectedErr: true,
			expectedMsg: "at most 1000",
		},
		{
			name:   "MV-04d should pass when the PreAuth details have 1000 chars",
			target: "PreAuth details",
			field:  "details",
			fill:   "d",
			length: 1000,
		},
		{
			name:        "MV-04d should fail when the PreAuth details have 1001 chars",
			target:      "PreAuth details",
			field:       "details",
			fill:        "d",
			length:      1001,
			expectedErr: true,
			expectedMsg: "at most 1000",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validate[tc.target](strings.Repeat(tc.fill, tc.length))

			assertField(t, errs, tc.field, tc.expectedErr, tc.expectedMsg)
		})
	}
}

// Caso MV-05 (parcial) · PRE_AUTH sin cédula
// Técnica: Partición en clases de equivalencia.
// Entrada: nil, "" (AccessGrant); "" (PreAuth); QR sin cédula; cédula válida
// Debe hacer / esperado: error "required for PRE_AUTH"/"required"; QR ok
func TestValidate_MV05(t *testing.T) {
	testCases := []struct {
		name        string
		validate    func() map[string][]string
		expectedErr bool
		expectedMsg string
	}{
		{
			name: "MV-05a should fail when an AccessGrant PRE_AUTH has no id number (nil)",
			validate: func() map[string][]string {
				r := okAG()
				r.Method = MethodPreAuth
				return r.validate()
			},
			expectedErr: true, expectedMsg: "required for PRE_AUTH",
		},
		{
			name: "MV-05b should fail when an AccessGrant PRE_AUTH has an empty id number",
			validate: func() map[string][]string {
				r := okAG()
				r.Method, r.VisitorIDNumber = MethodPreAuth, testutil.Ptr("")
				return r.validate()
			},
			expectedErr: true, expectedMsg: "required for PRE_AUTH",
		},
		{
			name:     "MV-05c should not require the id number when an AccessGrant is a QR",
			validate: func() map[string][]string { return okAG().validate() },
		},
		{
			name: "MV-05d should pass when an AccessGrant PRE_AUTH has a valid id number",
			validate: func() map[string][]string {
				r := okAG()
				r.Method, r.VisitorIDNumber = MethodPreAuth, testutil.Ptr("1010")
				return r.validate()
			},
		},
		{
			name: "MV-05e should fail when a PreAuth has an empty id number",
			validate: func() map[string][]string {
				r := okPA()
				r.VisitorIDNumber = ""
				return r.validate()
			},
			expectedErr: true, expectedMsg: "required",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := tc.validate()

			assertField(t, errs, "visitor_id_number", tc.expectedErr, tc.expectedMsg)
			if !tc.expectedErr {
				assert.Empty(t, errs)
			}
		})
	}
}

// Caso MV-06 · visitor_type
// Técnica: Partición en clases de equivalencia.
// Entrada: 5 válidos; "visitor", "", "OTHER"
// Debe hacer / esperado: ok / error
func TestValidate_MV06(t *testing.T) {
	testCases := []struct {
		name        string
		visitorType string
		expectedErr bool
	}{
		{
			name:        "MV-06a should pass when the visitor type is DELIVERY",
			visitorType: VisitorTypeDelivery,
		},
		{
			name:        "MV-06a should pass when the visitor type is VISITOR",
			visitorType: VisitorTypeVisitor,
		},
		{
			name:        "MV-06a should pass when the visitor type is SERVICE",
			visitorType: VisitorTypeService,
		},
		{
			name:        "MV-06a should pass when the visitor type is CONTRACTOR",
			visitorType: VisitorTypeContractor,
		},
		{
			name:        "MV-06a should pass when the visitor type is GUEST",
			visitorType: VisitorTypeGuest,
		},
		{
			name:        "MV-06b should fail when the visitor type is lowercase",
			visitorType: "visitor",
			expectedErr: true,
		},
		{
			name:        "MV-06b should fail when the visitor type is empty",
			visitorType: "",
			expectedErr: true,
		},
		{
			name:        "MV-06b should fail when the visitor type is unknown",
			visitorType: "OTHER",
			expectedErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ag, pa := okAG(), okPA()
			ag.VisitorType, pa.VisitorType = tc.visitorType, tc.visitorType

			agErrs, paErrs := ag.validate(), pa.validate()

			assertField(t, agErrs, "visitor_type", tc.expectedErr, "must be one of")
			assertField(t, paErrs, "visitor_type", tc.expectedErr, "must be one of")
		})
	}
}

// Caso MV-07 · ventana de fechas en los 4 requests (a–h)
// Técnica: Partición en clases de equivalencia, Valores límite.
// Entrada: until−1 min; from==until; from>until; from<until; until cero; from puntero a cero; from
// nil; from cero obligatorio en Batch/PreAuth
// Debe hacer / esperado: "must not be in the past"; "must be after valid_from"; ok; exactamente
// [required]; ok; ok; "required"
func TestValidate_MV07(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Minute)
	pastFrom := past.Add(-time.Hour)
	same := now.Add(time.Hour)
	laterFrom, soonerUntil := now.Add(3*time.Hour), now.Add(time.Hour)
	okFrom, okUntil := now.Add(time.Minute), now.Add(time.Hour)
	zero := time.Time{}

	windows := map[string]func(from *time.Time, until time.Time) map[string][]string{
		"AccessGrant": func(f *time.Time, u time.Time) map[string][]string {
			r := okAG()
			r.ValidFrom, r.ValidUntil = f, u
			return r.validate()
		},
		"QRCode": func(f *time.Time, u time.Time) map[string][]string {
			r := okQR()
			r.ValidFrom, r.ValidUntil = f, u
			return r.validate()
		},
		"Batch": func(f *time.Time, u time.Time) map[string][]string {
			r := okBatch()
			if f != nil {
				r.ValidFrom = *f
			}
			r.ValidUntil = u
			return r.validate()
		},
		"PreAuth": func(f *time.Time, u time.Time) map[string][]string {
			r := okPA()
			if f != nil {
				r.ValidFrom = *f
			}
			r.ValidUntil = u
			return r.validate()
		},
	}
	type window struct {
		name        string
		from        *time.Time
		until       time.Time
		field       string
		expectedErr bool
		expectedMsg string
		onlyFor     []string // vacío = los 4 requests
	}
	windowCases := []window{
		{
			name:        "MV-07a should fail with 'must not be in the past' when valid_until is in the past",
			from:        &pastFrom,
			until:       past,
			field:       "valid_until",
			expectedErr: true,
			expectedMsg: "must not be in the past",
		},
		{
			name:        "MV-07b should fail with 'must be after valid_from' when from equals until",
			from:        &same,
			until:       same,
			field:       "valid_until",
			expectedErr: true,
			expectedMsg: "must be after valid_from",
		},
		{
			name:        "MV-07c should fail with 'must be after valid_from' when from is after until",
			from:        &laterFrom,
			until:       soonerUntil,
			field:       "valid_until",
			expectedErr: true,
			expectedMsg: "must be after valid_from",
		},
		{
			name:  "MV-07d should pass when from is before until",
			from:  &okFrom,
			until: okUntil,
			field: "valid_until",
		},
		{
			name:    "MV-07f should ignore valid_from when it points to a zero time",
			from:    &zero,
			until:   now.Add(time.Hour),
			field:   "valid_until",
			onlyFor: []string{"AccessGrant"},
		},
		{
			name:    "MV-07g should treat valid_from as optional when it is nil",
			from:    nil,
			until:   now.Add(time.Hour),
			field:   "valid_until",
			onlyFor: []string{"AccessGrant", "QRCode"},
		},
	}

	for _, wc := range windowCases {
		for request, run := range windows {
			if len(wc.onlyFor) > 0 && !slices.Contains(wc.onlyFor, request) {
				continue
			}
			t.Run(wc.name+" ("+request+")", func(t *testing.T) {
				from := wc.from
				if from != nil {
					copied := *from
					from = &copied
				}

				errs := run(from, wc.until)

				assertField(t, errs, wc.field, wc.expectedErr, wc.expectedMsg)
			})
		}
	}

	for request, run := range windows {
		t.Run("MV-07e should report exactly [required] without duplicates when valid_until is zero ("+request+")", func(t *testing.T) {
			from := now

			errs := run(&from, time.Time{})

			assert.Equal(t, []string{"required"}, errs["valid_until"])
		})
	}

	validFromRequired := map[string]func() map[string][]string{
		"Batch": func() map[string][]string { b := okBatch(); b.ValidFrom = time.Time{}; return b.validate() },
		"PreAuth": func() map[string][]string {
			p := okPA()
			p.ValidFrom = time.Time{}
			return p.validate()
		},
	}
	for request, run := range validFromRequired {
		t.Run("MV-07h should fail with required when valid_from is zero ("+request+")", func(t *testing.T) {
			errs := run()

			assertField(t, errs, "valid_from", true, "required")
		})
	}
}

// Caso MV-08 · method
// Técnica: Partición en clases de equivalencia.
// Entrada: QR, PRE_AUTH, "", "qr"
// Debe hacer / esperado: ok / ok / error / error
func TestValidate_MV08(t *testing.T) {
	testCases := []struct {
		name        string
		method      string
		expectedErr bool
	}{
		{
			name:   "should pass when the method is QR",
			method: MethodQR,
		},
		{
			name:   "should pass when the method is PRE_AUTH",
			method: MethodPreAuth,
		},
		{
			name:        "should fail when the method is empty",
			method:      "",
			expectedErr: true,
		},
		{
			name:        "should fail when the method is lowercase",
			method:      "qr",
			expectedErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := okAG()
			r.Method = tc.method
			if tc.method == MethodPreAuth {
				r.VisitorIDNumber = testutil.Ptr("1")
			}

			errs := r.validate()

			assertField(t, errs, "method", tc.expectedErr, "must be QR or PRE_AUTH")
		})
	}
}

// Caso MV-10 · unit_id nil
// Técnica: Partición en clases de equivalencia.
// Entrada: 4 requests
// Debe hacer / esperado: error "required" en unit_id
func TestValidate_MV10(t *testing.T) {
	testCases := []struct {
		name     string
		validate func() map[string][]string
	}{
		{
			name:     "should fail with required on unit_id when the AccessGrant has no unit",
			validate: func() map[string][]string { r := okAG(); r.UnitID = uuid.Nil; return r.validate() },
		},
		{
			name:     "should fail with required on unit_id when the PreAuth has no unit",
			validate: func() map[string][]string { r := okPA(); r.UnitID = uuid.Nil; return r.validate() },
		},
		{
			name:     "should fail with required on unit_id when the QRCode has no unit",
			validate: func() map[string][]string { r := okQR(); r.UnitID = uuid.Nil; return r.validate() },
		},
		{
			name:     "should fail with required on unit_id when the Batch has no unit",
			validate: func() map[string][]string { r := okBatch(); r.UnitID = uuid.Nil; return r.validate() },
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errs := tc.validate()

			assertField(t, errs, "unit_id", true, "required")
		})
	}
}

func okAG() CreateAccessGrantRequest {
	return CreateAccessGrantRequest{
		UnitID: uuid.New(), Method: MethodQR, VisitorType: VisitorTypeGuest, VisitorName: "Ana",
		ValidUntil: time.Now().Add(2 * time.Hour),
	}
}

func okPA() CreatePreAuthRequest {
	return CreatePreAuthRequest{
		UnitID: uuid.New(), VisitorName: "Ana", VisitorIDNumber: "123", VisitorType: VisitorTypeGuest,
		ValidFrom: time.Now(), ValidUntil: time.Now().Add(2 * time.Hour),
	}
}

func okQR() CreateQRCodeRequest {
	return CreateQRCodeRequest{UnitID: uuid.New(), ValidUntil: time.Now().Add(2 * time.Hour)}
}

func okBatch() CreateQRBatchRequest {
	return CreateQRBatchRequest{UnitID: uuid.New(), Quantity: 10, ValidFrom: time.Now(), ValidUntil: time.Now().Add(2 * time.Hour)}
}

// assertField exige que errs tenga error en field (y, si msg != "", que lo contenga) o que no tenga errores.
func assertField(t *testing.T, errs map[string][]string, field string, expectedErr bool, msg string) {
	t.Helper()
	got := errs[field]
	if !expectedErr {
		assert.Empty(t, got, "campo %q (todos: %v)", field, errs)
		return
	}
	if assert.NotEmpty(t, got, "campo %q (todos: %v)", field, errs) && msg != "" {
		assert.Contains(t, strings.Join(got, "|"), msg, "campo %q", field)
	}
}
