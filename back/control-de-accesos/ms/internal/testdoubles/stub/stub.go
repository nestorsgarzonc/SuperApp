// Package stub contiene dobles con respuestas fijas o programadas (STUBs).
package stub

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"controldeaccesos/internal/directory"
	"controldeaccesos/internal/qrsystem"
)

// Reply es una respuesta programada de Transport: un error de red (Err) o un código HTTP.
type Reply struct {
	Status int
	Err    error
}

// SentRequest es la copia (spy) de una petición que llegó al transporte.
type SentRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
	At     time.Time
}

// Transport es un STUB + SPY de http.RoundTripper: responde en orden con
// Replies (la última se repite) y registra cada petición.
type Transport struct {
	mu      sync.Mutex
	replies []Reply
	reqs    []SentRequest
}

// NewTransport crea un transporte con las respuestas dadas.
func NewTransport(replies ...Reply) *Transport { return &Transport{replies: replies} }

// RoundTrip implementa http.RoundTripper.
func (s *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		r.Body.Close()
	}
	s.mu.Lock()
	idx := len(s.reqs)
	s.reqs = append(s.reqs, SentRequest{Method: r.Method, URL: r.URL.String(), Header: r.Header.Clone(), Body: body, At: time.Now()})
	rep := s.replies[min(idx, len(s.replies)-1)]
	s.mu.Unlock()
	if rep.Err != nil {
		return nil, rep.Err
	}
	return &http.Response{StatusCode: rep.Status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
}

// Requests devuelve una copia de lo registrado.
func (s *Transport) Requests() []SentRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]SentRequest(nil), s.reqs...)
}

// ComplexChecker es un STUB (respuesta fija) con SPY de argumentos.
type ComplexChecker struct {
	OK         bool
	Err        error
	Calls      int
	GotUser    uuid.UUID
	GotComplex uuid.UUID
}

func (s *ComplexChecker) IsUserAssociatedWithComplex(_ context.Context, u, c uuid.UUID) (bool, error) {
	s.Calls++
	s.GotUser, s.GotComplex = u, c
	return s.OK, s.Err
}

// UnitChecker es igual que ComplexChecker, para unidades.
type UnitChecker struct {
	OK      bool
	Err     error
	Calls   int
	GotUser uuid.UUID
	GotUnit uuid.UUID
}

func (s *UnitChecker) IsUserAssociatedWithUnit(_ context.Context, u, unit uuid.UUID) (bool, error) {
	s.Calls++
	s.GotUser, s.GotUnit = u, unit
	return s.OK, s.Err
}

// StaffChecker es un STUB + SPY para RequireStaffMiddleware.
type StaffChecker struct {
	OK      bool
	Calls   int
	GotRole string
}

func (s *StaffChecker) IsStaffOfComplex(_ context.Context, _, _ uuid.UUID, role string) (bool, error) {
	s.Calls++
	s.GotRole = role
	return s.OK, nil
}

// es un FAKE que decide según un mapa "userID|complexID|role".
type FakeStaff struct {
	Staff map[string]bool
	Err   error
}

func (f FakeStaff) IsStaffOfComplex(_ context.Context, u, c uuid.UUID, role string) (bool, error) {
	return f.Staff[u.String()+"|"+c.String()+"|"+role], f.Err
}

// MembershipDirectory es un STUB del directorio de membresías y roles.
type MembershipDirectory struct {
	Memberships []directory.Membership
	Role        string
	Found       bool
	Err         error
}

func (f MembershipDirectory) ListMemberships(context.Context, uuid.UUID) ([]directory.Membership, error) {
	return f.Memberships, f.Err
}

func (f MembershipDirectory) GetUserComplexRole(context.Context, uuid.UUID, uuid.UUID) (string, bool, error) {
	return f.Role, f.Found, f.Err
}

func (f MembershipDirectory) GetUserDisplayName(context.Context, uuid.UUID) (string, error) {
	return "Ana", nil
}

// Directory es un STUB del directorio de unidades y usuarios.
type Directory struct {
	ComplexID   uuid.UUID
	Missing     bool  // GetUnitComplexID -> found=false
	LookupErr   error // GetUnitComplexID -> error
	UnitName    string
	UnitErr     error
	DisplayName string
	DisplayErr  error
	Members     []uuid.UUID
	MembersErr  error
}

func (d Directory) GetUnitComplexID(context.Context, uuid.UUID) (uuid.UUID, bool, error) {
	if d.LookupErr != nil {
		return uuid.Nil, false, d.LookupErr
	}
	return d.ComplexID, !d.Missing, nil
}

func (d Directory) GetUnitName(context.Context, uuid.UUID) (string, error) {
	return d.UnitName, d.UnitErr
}

func (d Directory) GetUserDisplayName(context.Context, uuid.UUID) (string, error) {
	return d.DisplayName, d.DisplayErr
}

func (d Directory) GetUnitMemberIDs(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return d.Members, d.MembersErr
}

// MembershipCall es una consulta registrada por Membership.
type MembershipCall struct{ User, Unit uuid.UUID }

// Membership es un STUB + SPY del UnitMembershipChecker.
type Membership struct {
	mu    sync.Mutex
	OK    bool
	Err   error
	Calls []MembershipCall
}

func (m *Membership) IsUserAssociatedWithUnit(_ context.Context, user, unit uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, MembershipCall{user, unit})
	return m.OK, m.Err
}

// CallCount devuelve cuántas consultas se hicieron.
func (m *Membership) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Calls)
}

// QR es un STUB + SPY del QRSystem. Entrega los códigos de Codes en orden
// (luego uuid aleatorio). IssueErr / ScanErr simulan el sistema caído.
type QR struct {
	mu       sync.Mutex
	Codes    []string
	IssueErr error
	ScanErr  error
	Avail    qrsystem.Public
	issued   int
	scanned  int
}

func (q *QR) Issue(context.Context) (string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.IssueErr != nil {
		return "", q.IssueErr
	}
	i := q.issued
	q.issued++
	if i < len(q.Codes) {
		return q.Codes[i], nil
	}
	return uuid.NewString(), nil
}

func (q *QR) Scan(context.Context) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.scanned++
	return q.ScanErr
}

func (q *QR) Availability() qrsystem.Public { return q.Avail }

// Counts devuelve cuántos códigos se emitieron y cuántos se escanearon.
func (q *QR) Counts() (issued, scanned int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.issued, q.scanned
}
