package access

// C2 — gestión de pases (service). Dobles: memRepo (fake), noCallsRepo (mock
// estricto), stub.Directory, stub.Membership (stub+logs), stub.QR, spy.Auditor y
// chanNotifier. Sin reloj ni aleatoriedad relevantes.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"controldeaccesos/internal/audit"
	"controldeaccesos/internal/notifier"
	"controldeaccesos/internal/qrsystem"
	"controldeaccesos/internal/testutil"
)

func TestCheckUnitOwnership_GS01(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "should return ErrUnitNotFound when the unit does not exist in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "should return ErrUnitNotFound when the unit does not exist in CreateQRBatch",
			operation: "CreateQRBatch",
		},
		{
			name:      "should return ErrUnitNotFound when the unit does not exist in CreatePreAuth",
			operation: "CreatePreAuth",
		},
		{
			name:      "should return ErrUnitNotFound when the unit does not exist in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.Missing = true
			w.build()
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitNotFound)
			assert.Zero(t, w.mem.CallCount(), "no debe consultarse la membresia de una unidad inexistente")
			assertDeniedGuard(t, w, err)
		})
	}
}

func TestCheckUnitOwnership_GS02(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "should return ErrUnitComplexMismatch when the unit belongs to another complex in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "should return ErrUnitComplexMismatch when the unit belongs to another complex in CreateQRBatch",
			operation: "CreateQRBatch",
		},
		{
			name:      "should return ErrUnitComplexMismatch when the unit belongs to another complex in CreatePreAuth",
			operation: "CreatePreAuth",
		},
		{
			name:      "should return ErrUnitComplexMismatch when the unit belongs to another complex in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.ComplexID = uuid.New()
			w.build()
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitComplexMismatch)
			assert.Zero(t, w.mem.CallCount(), "no debe consultarse la membresia si la unidad es de otro conjunto")
			assertDeniedGuard(t, w, err)
		})
	}
}

func TestCheckUnitOwnership_GS03(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "should return ErrUnitAccessDenied when the user is not a member in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "should return ErrUnitAccessDenied when the user is not a member in CreateQRBatch",
			operation: "CreateQRBatch",
		},
		{
			name:      "should return ErrUnitAccessDenied when the user is not a member in CreatePreAuth",
			operation: "CreatePreAuth",
		},
		{
			name:      "should return ErrUnitAccessDenied when the user is not a member in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.mem.OK = false
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			require.Len(t, w.mem.Calls, 1, "la membresia debe consultarse una vez")
			assert.Equal(t, w.userID, w.mem.Calls[0].User)
			assert.Equal(t, w.unitID, w.mem.Calls[0].Unit)
			assertDeniedGuard(t, w, err)
		})
	}
}

func TestCheckUnitOwnership_GS04(t *testing.T) {
	boom := errors.New("membership db down")
	testCases := []struct {
		name      string
		checkErr  error
		operation string
	}{
		{
			name:      "should propagate the original error and not turn it into a denial when the membership checker fails",
			checkErr:  boom,
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.mem.Err = tc.checkErr
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, tc.checkErr)
			assert.NotErrorIs(t, err, ErrUnitAccessDenied)
			assertDeniedGuard(t, w, err)
		})
	}
}

func TestCheckUnitOwnership_GS05(t *testing.T) {
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "should return ErrUnitAccessDenied when there is no unit checker",
			operation: "CreatePreAuth",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.svc.unitChecker = nil
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			assertDeniedGuard(t, w, err)
		})
	}
}

func TestCheckUnitOwnership_GS06(t *testing.T) {
	boom := errors.New("directory down")
	testCases := []struct {
		name        string
		lookupErr   error
		operation   string
		expectedMsg string
	}{
		{
			name:        "should wrap the error as 'failed to load unit' and not as ErrUnitNotFound when the directory fails",
			lookupErr:   boom,
			operation:   "CreateQRCode",
			expectedMsg: "failed to load unit",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.dir.LookupErr = tc.lookupErr
			w.build()
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, tc.lookupErr)
			assert.ErrorContains(t, err, tc.expectedMsg)
			assert.NotErrorIs(t, err, ErrUnitNotFound, "un fallo del directorio no es 'unidad inexistente'")
			assertDeniedGuard(t, w, err)
		})
	}
}

func TestCreateAccessGrant_GS07(t *testing.T) {
	until := time.Now().Add(time.Hour)
	boom := errors.New("insert failed")
	testCases := []struct {
		name           string
		method         string
		qrCodes        []string
		repoErr        error
		expectedQRCode string
		expectedIssued int
		expectedErr    error
		expectedAudits int
	}{
		{
			name:           "should use the code of the QR system when the method is QR",
			method:         MethodQR,
			qrCodes:        []string{"CODE-1"},
			expectedQRCode: "CODE-1",
			expectedIssued: 1,
			expectedAudits: 1,
		},
		{
			name:           "should not issue a QR when the method is PRE_AUTH",
			method:         MethodPreAuth,
			expectedAudits: 1,
		},
		{
			name:        "should propagate the repository error without auditing ALLOWED when the insert fails",
			method:      MethodPreAuth,
			repoErr:     boom,
			expectedErr: boom,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.Codes = tc.qrCodes
			if tc.repoErr != nil {
				w.repo.errOn["CreateAccessGrant"] = tc.repoErr
			}
			req := CreateAccessGrantRequest{UnitID: w.unitID, Method: tc.method, VisitorType: VisitorTypeGuest, VisitorName: "Luis", ValidUntil: until}
			if tc.method == MethodPreAuth {
				req.VisitorIDNumber = testutil.Ptr("77")
			}

			g, err := w.svc.CreateAccessGrant(w.ctx(), w.complexID, w.userID, req)

			if tc.expectedErr != nil {
				assert.ErrorIs(t, err, tc.expectedErr)
				assert.Empty(t, w.aud.All())
				return
			}
			require.NoError(t, err)
			require.Len(t, w.repo.createReqs, 1)
			assert.Equal(t, tc.expectedQRCode, w.repo.createReqs[0].qrCode)
			issued, _ := w.qr.Counts()
			assert.Equal(t, tc.expectedIssued, issued)
			assert.Len(t, w.aud.All(), tc.expectedAudits)
			if tc.method == MethodQR {
				require.NotNil(t, g.QRCodeHash)
				assert.Equal(t, tc.expectedQRCode, *g.QRCodeHash)
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultAllowed, e.Result)
				require.NotNil(t, e.ResourceID)
				assert.Equal(t, g.ID, *e.ResourceID)
			}
		})
	}
}

func TestCreateQRCode_GS08(t *testing.T) {
	down := &qrsystem.UnavailableError{Cause: qrsystem.CauseCircuitOpen, RetryAfter: 5 * time.Second}
	testCases := []struct {
		name      string
		operation string
	}{
		{
			name:      "should return ErrUnavailable and write nothing when the QR system is down in CreateQRCode",
			operation: "CreateQRCode",
		},
		{
			name:      "should return ErrUnavailable and write nothing when the QR system is down in CreateAccessGrant",
			operation: "CreateAccessGrant",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.IssueErr = down
			w.svc.repo = noCallsRepo{t}

			err := w.createOps()[tc.operation]()

			assert.ErrorIs(t, err, qrsystem.ErrUnavailable)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, "qr system unavailable", e.Reason)
			assert.Equal(t, ActionCreateGrant, e.Action)
		})
	}
}

func TestCreateQRCode_GS09(t *testing.T) {
	until := time.Now().Add(time.Hour)
	boom := errors.New("insert failed")
	testCases := []struct {
		name  string
		setup func(w *world)
		visit *string
		check func(t *testing.T, w *world, resp *AccessGrantResponse, err error)
	}{
		{
			name:  "should default to Guest and return a valid PNG data URL when no visitor name is given",
			setup: func(w *world) { w.qr.Codes = []string{"ABC123"} },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Guest", w.repo.createReqs[0].VisitorName)
				assert.Equal(t, "Guest", resp.VisitorName)
				assert.Equal(t, MethodQR, w.repo.createReqs[0].Method)
				assert.Equal(t, VisitorTypeVisitor, w.repo.createReqs[0].VisitorType)
				const prefix = "data:image/png;base64,"
				require.True(t, strings.HasPrefix(resp.QRCodeURL, prefix), "QRCodeURL sin prefijo")
				png, decodeErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(resp.QRCodeURL, prefix))
				require.NoError(t, decodeErr)
				assert.True(t, bytes.HasPrefix(png, []byte("\x89PNG")), "la imagen debe ser un PNG valido")
				assert.Equal(t, "A-101", resp.UnitName)
				assert.Equal(t, "Ana", resp.CreatorName)
				assert.Equal(t, audit.ResultAllowed, w.aud.Only(t).Result)
			},
		},
		{
			name:  "should keep the visitor name when it is provided",
			visit: testutil.Ptr("Marta"),
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Marta", resp.VisitorName)
			},
		},
		{
			name:  "should use Unknown Unit when the unit name lookup fails",
			setup: func(w *world) { w.dir.UnitErr = errors.New("x"); w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Unknown Unit", resp.UnitName)
			},
		},
		{
			name:  "should use Self when the creator display name is empty",
			setup: func(w *world) { w.dir.DisplayName = ""; w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Self", resp.CreatorName)
			},
		},
		{
			name:  "should use Self when the creator display name is blank",
			setup: func(w *world) { w.dir.DisplayName = "   "; w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Self", resp.CreatorName)
			},
		},
		{
			name:  "should use Self when the creator display name lookup fails",
			setup: func(w *world) { w.dir.DisplayName, w.dir.DisplayErr = "Ana", errors.New("x"); w.build() },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Equal(t, "Self", resp.CreatorName)
			},
		},
		{
			name:  "should create the grant without an image when the code is too long",
			setup: func(w *world) { w.qr.Codes = []string{strings.Repeat("A", 4000)} },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				require.NoError(t, err)
				assert.Empty(t, resp.QRCodeURL)
				assert.NotEqual(t, uuid.Nil, resp.ID)
			},
		},
		{
			name:  "should propagate the error when the repository fails",
			setup: func(w *world) { w.repo.errOn["CreateAccessGrant"] = boom },
			check: func(t *testing.T, w *world, resp *AccessGrantResponse, err error) {
				assert.ErrorIs(t, err, boom)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			if tc.setup != nil {
				tc.setup(w)
			}

			resp, err := w.svc.CreateQRCode(w.ctx(), w.complexID, w.userID, CreateQRCodeRequest{UnitID: w.unitID, VisitorName: tc.visit, ValidUntil: until})

			tc.check(t, w, resp, err)
		})
	}
}

func TestCreatePreAuth_GS10(t *testing.T) {
	boom := errors.New("x")
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should persist a PRE_AUTH grant, audit ALLOWED and notify only the neighbour when it is created",
			run: func(t *testing.T) {
				w := newWorld()
				neighbour := uuid.New()
				w.dir.Members = []uuid.UUID{w.userID, neighbour}
				n := w.withNotifier()
				from, until := time.Now(), time.Now().Add(3*time.Hour)
				detail := "entrega"

				g, err := w.svc.CreatePreAuth(w.ctx(), w.complexID, w.userID, CreatePreAuthRequest{UnitID: w.unitID, VisitorName: "Luis", VisitorIDNumber: "C-123", VisitorType: VisitorTypeDelivery, ValidFrom: from, ValidUntil: until, Details: &detail})

				require.NoError(t, err)
				r := w.repo.createReqs[0]
				assert.Equal(t, MethodPreAuth, r.Method)
				require.NotNil(t, r.VisitorIDNumber)
				assert.Equal(t, "C-123", *r.VisitorIDNumber)
				assert.Equal(t, VisitorTypeDelivery, r.VisitorType)
				require.NotNil(t, r.Details)
				assert.Equal(t, detail, *r.Details)
				issued, _ := w.qr.Counts()
				assert.Zero(t, issued, "PRE_AUTH no usa el sistema QR")
				assert.Nil(t, g.QRCodeHash)
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultAllowed, e.Result)
				assert.Equal(t, ActionCreateGrant, e.Action)
				ev := waitEvent(t, *n)
				assert.Equal(t, eventGrantCreated, ev.Data["event"])
				assert.Equal(t, []uuid.UUID{neighbour}, ev.UserIDs, "la notificacion debe ir al vecino y no al actor")
				assert.Equal(t, notifier.CategoryAccess, ev.Category)
			},
		},
		{
			name: "should propagate the error when the repository fails",
			run: func(t *testing.T) {
				w := newWorld()
				w.repo.errOn["CreateAccessGrant"] = boom

				_, err := w.svc.CreatePreAuth(w.ctx(), w.complexID, w.userID, CreatePreAuthRequest{UnitID: w.unitID})

				assert.ErrorIs(t, err, boom)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

func TestGetAccessGrant_GS11(t *testing.T) {
	testCases := []struct {
		name           string
		expectedReason string
	}{
		{
			name:           "should return ErrUnitAccessDenied without checking membership when the grant belongs to another complex",
			expectedReason: "cross-tenant access attempt",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := w.grant(func(g *AccessGrant) { g.ComplexID = uuid.New() })

			got, err := w.svc.GetAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			assert.Nil(t, got)
			assert.Zero(t, w.mem.CallCount(), "no debe consultarse la membresia de un pase de otro conjunto")
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, ActionGetGrant, e.Action)
			assert.Equal(t, tc.expectedReason, e.Reason)
		})
	}
}

func TestGetAccessGrant_GS12(t *testing.T) {
	testCases := []struct {
		name           string
		isMember       bool
		existing       bool
		expectedErr    error
		expectedAudits int
	}{
		{
			name:           "should return ErrUnitAccessDenied and audit DENIED when the user is not a member",
			existing:       true,
			expectedErr:    ErrUnitAccessDenied,
			expectedAudits: 1,
		},
		{
			name:        "should return ErrAccessGrantNotFound when the grant does not exist",
			isMember:    true,
			expectedErr: ErrAccessGrantNotFound,
		},
		{
			name:     "should return the grant when the user is a member",
			isMember: true,
			existing: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.mem.OK = tc.isMember
			id := uuid.New()
			if tc.existing {
				id = w.grant(nil).ID
			}

			got, err := w.svc.GetAccessGrant(w.ctx(), w.complexID, w.userID, id)

			assert.ErrorIs(t, err, tc.expectedErr)
			assert.Len(t, w.aud.All(), tc.expectedAudits)
			if tc.expectedErr != nil {
				assert.Nil(t, got)
			} else {
				require.NotNil(t, got)
				assert.Equal(t, id, got.ID)
			}
			if tc.expectedAudits == 1 {
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultDenied, e.Result)
				assert.Equal(t, ErrUnitAccessDenied.Error(), e.Reason)
			}
		})
	}
}

func TestCancelAccessGrant_GS13(t *testing.T) {
	testCases := []struct {
		name  string
		setup func(w *world) AccessGrant
	}{
		{
			name:  "should deny and keep the grant ACTIVE when it belongs to another complex",
			setup: func(w *world) AccessGrant { return w.grant(func(g *AccessGrant) { g.ComplexID = uuid.New() }) },
		},
		{
			name: "should deny and keep the grant ACTIVE when the user is not a member",
			setup: func(w *world) AccessGrant {
				w.mem.OK = false
				return w.grant(nil)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			g := tc.setup(w)

			err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

			assert.ErrorIs(t, err, ErrUnitAccessDenied)
			assert.Zero(t, w.repo.count("CancelAccessGrant"))
			assert.Equal(t, StatusActive, w.repo.snapshot(g.ID).Status, "el pase no debe cancelarse")
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultDenied, e.Result)
			assert.Equal(t, ActionCancelGrant, e.Action)
		})
	}
}

func TestCancelAccessGrant_GS14(t *testing.T) {
	boom := errors.New("update failed")
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should cancel the grant, audit ALLOWED and notify the neighbour when the user is a member",
			run: func(t *testing.T) {
				w := newWorld()
				neighbour := uuid.New()
				w.dir.Members = []uuid.UUID{w.userID, neighbour}
				n := w.withNotifier()
				g := w.grant(nil)

				err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

				require.NoError(t, err)
				assert.Equal(t, StatusCancelled, w.repo.snapshot(g.ID).Status)
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultAllowed, e.Result)
				assert.Equal(t, ActionCancelGrant, e.Action)
				require.NotNil(t, e.ResourceID)
				assert.Equal(t, g.ID, *e.ResourceID)
				ev := waitEvent(t, *n)
				assert.Equal(t, eventGrantCancelled, ev.Data["event"])
				assert.Equal(t, []uuid.UUID{neighbour}, ev.UserIDs)
			},
		},
		{
			name: "should return ErrAccessGrantNotFound when the grant does not exist",
			run: func(t *testing.T) {
				w := newWorld()

				err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, uuid.New())

				assert.ErrorIs(t, err, ErrAccessGrantNotFound)
			},
		},
		{
			name: "should not audit ALLOWED when the write fails",
			run: func(t *testing.T) {
				w := newWorld()
				w.repo.errOn["CancelAccessGrant"] = boom
				g := w.grant(nil)

				err := w.svc.CancelAccessGrant(w.ctx(), w.complexID, w.userID, g.ID)

				assert.ErrorIs(t, err, boom)
				assert.Empty(t, w.aud.All())
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

func TestCreateQRBatch_GS16(t *testing.T) {
	boom := errors.New("tx failed")
	testCases := []struct {
		name           string
		quantity       int
		issueErr       error
		txErr          error
		expectedErr    error
		expectedMsg    string
		expectedReason string
	}{
		{
			name:           "should write nothing and audit DENIED when the first code fails",
			quantity:       5,
			issueErr:       &qrsystem.UnavailableError{Cause: qrsystem.CauseError},
			expectedErr:    qrsystem.ErrUnavailable,
			expectedReason: "qr system unavailable",
		},
		{
			name:           "should create 1 grant in one transaction when the quantity is 1",
			quantity:       1,
			expectedReason: "batch of 1",
		},
		{
			name:           "should create 100 grants in one transaction when the quantity is 100",
			quantity:       100,
			expectedReason: "batch of 100",
		},
		{
			name:        "should wrap the error and not audit ALLOWED when the transaction fails",
			quantity:    3,
			txErr:       boom,
			expectedErr: boom,
			expectedMsg: "failed to create QR batch",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.IssueErr = tc.issueErr
			if tc.issueErr != nil {
				w.svc.repo = noCallsRepo{t}
			}
			if tc.txErr != nil {
				w.repo.errOn["CreateAccessGrantsTx"] = tc.txErr
			}

			grants, err := w.svc.CreateQRBatch(w.ctx(), w.complexID, w.userID, CreateQRBatchRequest{UnitID: w.unitID, Quantity: tc.quantity, ValidFrom: time.Now(), ValidUntil: time.Now().Add(2 * time.Hour)})

			if tc.expectedErr != nil {
				assert.ErrorIs(t, err, tc.expectedErr)
				if tc.expectedMsg != "" {
					assert.ErrorContains(t, err, tc.expectedMsg)
					assert.Empty(t, w.aud.All())
					return
				}
				e := w.aud.Only(t)
				assert.Equal(t, audit.ResultDenied, e.Result)
				assert.Equal(t, tc.expectedReason, e.Reason)
				return
			}
			require.NoError(t, err)
			assert.Len(t, grants, tc.quantity)
			assert.Equal(t, 1, w.repo.count("CreateAccessGrantsTx"), "todo debe ir en UNA transaccion")
			assert.Zero(t, w.repo.count("CreateAccessGrant"))
			assert.Len(t, w.repo.txReqs[0], tc.quantity)
			issued, _ := w.qr.Counts()
			assert.Equal(t, tc.quantity, issued)
			e := w.aud.Only(t)
			assert.Equal(t, audit.ResultAllowed, e.Result)
			assert.Equal(t, tc.expectedReason, e.Reason)
		})
	}
}

func TestQRSystemStatus_GS17(t *testing.T) {
	down := qrsystem.Public{Available: false, State: "OPEN", RetryAfterSeconds: 7}
	testCases := []struct {
		name     string
		wired    bool
		avail    qrsystem.Public
		expected qrsystem.Public
	}{
		{
			name:     "should report available and CLOSED when there is no QR system",
			expected: qrsystem.Public{Available: true, State: "CLOSED"},
		},
		{
			name:     "should report what the QR system says when it is wired",
			wired:    true,
			avail:    down,
			expected: down,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			w.qr.Avail = tc.avail
			if !tc.wired {
				w.svc.qr = nil
			}

			got := w.svc.QRSystemStatus()

			assert.Equal(t, tc.expected, got)
		})
	}
}

func TestNotify_GS18(t *testing.T) {
	grant := func(w *world, name string) *AccessGrant {
		return &AccessGrant{ID: uuid.New(), ComplexID: w.complexID, UnitID: w.unitID, VisitorName: name, Method: MethodQR}
	}
	expectNothing := func(t *testing.T, n *chanNotifier, wait time.Duration) {
		t.Helper()
		select {
		case ev := <-n.Events:
			assert.Fail(t, "no se esperaba notificacion", "%+v", ev)
		case <-time.After(wait):
		}
	}
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should use the default texts when the visitor and unit names are blank",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.Members, w.dir.UnitName = []uuid.UUID{uuid.New()}, "  "
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCreated, grant(w, "  "), nil)

				ev := waitEvent(t, *n)
				assert.Contains(t, ev.Body, "Un visitante")
				assert.Contains(t, ev.Body, "tu unidad")
			},
		},
		{
			name: "should include the visitor and unit names in the body when the grant is cancelled",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.Members = []uuid.UUID{uuid.New()}
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCancelled, grant(w, "Juan"), nil)

				ev := waitEvent(t, *n)
				assert.Equal(t, "Acceso cancelado", ev.Title)
				assert.Contains(t, ev.Body, "Juan")
				assert.Contains(t, ev.Body, "A-101")
			},
		},
		{
			name: "should not notify when resolving the members fails",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.MembersErr = errors.New("directory down")
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCreated, grant(w, "Juan"), nil)

				expectNothing(t, n, 200*time.Millisecond)
			},
		},
		{
			name: "should not notify when the event is unknown",
			run: func(t *testing.T) {
				w := newWorld()
				w.dir.Members = []uuid.UUID{uuid.New()}
				n := w.withNotifier()

				w.svc.notify(w.ctx(), "otro_evento", grant(w, "Juan"), nil)

				expectNothing(t, n, 200*time.Millisecond)
			},
		},
		{
			name: "should do nothing when there is no notifier or no grant",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.notify(w.ctx(), eventGrantCreated, grant(w, "Juan"), nil) // notifier nil
				n := w.withNotifier()

				w.svc.notify(w.ctx(), eventGrantCreated, nil, nil)

				expectNothing(t, n, 100*time.Millisecond)
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

func TestService_GS19(t *testing.T) {
	testCases := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "should filter by unit and status when GetUnitAccessGrants is called",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.repo = unitGrantsRepo{Repository: w.repo, want: w.unitID, t: t}
				status := StatusActive

				_, err := w.svc.GetUnitAccessGrants(w.ctx(), w.unitID, &status)

				assert.NoError(t, err)
			},
		},
		{
			name: "should return what the repository reports when GrantSummary is called",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.repo = summaryRepo{Repository: w.repo, sum: &GrantSummary{Total: 9, Active: 4}}

				got, err := w.svc.GrantSummary(w.ctx(), w.complexID)

				require.NoError(t, err)
				assert.Equal(t, 9, got.Total)
				assert.Equal(t, 4, got.Active)
			},
		},
		{
			name: "should send an empty qrCode to the repository when there is no QR system",
			run: func(t *testing.T) {
				w := newWorld()
				w.svc.qr = nil

				_, err := w.svc.CreateAccessGrant(w.ctx(), w.complexID, w.userID, CreateAccessGrantRequest{UnitID: w.unitID, Method: MethodQR, VisitorType: VisitorTypeGuest, VisitorName: "Luis", ValidUntil: w.validUntil()})

				require.NoError(t, err)
				assert.Empty(t, w.repo.createReqs[0].qrCode, "el repo deriva el codigo")
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t)
		})
	}
}

// ── dobles y utilidades ─────────────────────────────────────────────────────

func (w *world) validUntil() time.Time { return time.Now().Add(2 * time.Hour) }

// createOps son las 4 operaciones de escritura protegidas por checkUnitOwnership.
func (w *world) createOps() map[string]func() error {
	until := w.validUntil()
	return map[string]func() error{
		"CreateQRCode": func() error {
			_, err := w.svc.CreateQRCode(w.ctx(), w.complexID, w.userID, CreateQRCodeRequest{UnitID: w.unitID, ValidUntil: until})
			return err
		},
		"CreateQRBatch": func() error {
			_, err := w.svc.CreateQRBatch(w.ctx(), w.complexID, w.userID, CreateQRBatchRequest{UnitID: w.unitID, Quantity: 2, ValidFrom: time.Now(), ValidUntil: until})
			return err
		},
		"CreatePreAuth": func() error {
			_, err := w.svc.CreatePreAuth(w.ctx(), w.complexID, w.userID, CreatePreAuthRequest{UnitID: w.unitID, VisitorName: "Luis", VisitorIDNumber: "123", VisitorType: VisitorTypeGuest, ValidFrom: time.Now(), ValidUntil: until})
			return err
		},
		"CreateAccessGrant": func() error {
			_, err := w.svc.CreateAccessGrant(w.ctx(), w.complexID, w.userID, CreateAccessGrantRequest{UnitID: w.unitID, Method: MethodQR, VisitorType: VisitorTypeGuest, VisitorName: "Luis", ValidUntil: until})
			return err
		},
	}
}

// assertDeniedGuard verifica la salida de una guarda IDOR: error, repo intacto
// (el mock estricto ya falla si se toca), QR no emitido y auditoría DENIED.
func assertDeniedGuard(t *testing.T, w *world, err error) {
	t.Helper()
	issued, _ := w.qr.Counts()
	assert.Zero(t, issued, "no debe emitirse ningun QR antes de pasar las guardas")
	e := w.aud.Only(t)
	assert.Equal(t, audit.ResultDenied, e.Result)
	assert.Equal(t, ActionCreateGrant, e.Action)
	assert.Equal(t, err.Error(), e.Reason)
	require.NotNil(t, e.ActorID, "la auditoria debe identificar al actor")
	assert.Equal(t, w.userID, *e.ActorID)
	require.NotNil(t, e.ComplexID, "la auditoria debe identificar el complejo")
	assert.Equal(t, w.complexID, *e.ComplexID)
	require.NotNil(t, e.ResourceID, "la auditoria debe identificar la unidad")
	assert.Equal(t, w.unitID, *e.ResourceID)
}

// unitGrantsRepo / summaryRepo: STUBs de una sola respuesta sobre memRepo (el resto delega).
type unitGrantsRepo struct {
	Repository
	want uuid.UUID
	t    *testing.T
}

func (r unitGrantsRepo) GetUnitAccessGrants(_ context.Context, unit uuid.UUID, status *string) ([]*AccessGrant, error) {
	assert.Equal(r.t, r.want, unit)
	if assert.NotNil(r.t, status) {
		assert.Equal(r.t, StatusActive, *status)
	}
	return nil, nil
}

type summaryRepo struct {
	Repository
	sum *GrantSummary
}

func (r summaryRepo) GrantSummary(context.Context, uuid.UUID) (*GrantSummary, error) {
	return r.sum, nil
}
