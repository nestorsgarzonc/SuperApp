/**
 * S3 · Front ↔ API Gateway (conector K3: HTTP /api/v1, JSON).
 *
 * Componentes reales: el código del front que habla con el backend (authApi.login,
 * lib/http, shared/api/client, accessApi) y el gateway real. Detrás del gateway
 * corren auth, control-de-accesos, Postgres y Redis reales (fuera de S3, pero no
 * se sustituyen). Cada prueba lleva su ID de caso al inicio del nombre.
 */
import { describe, expect, it, vi } from 'vitest';
import { inject } from 'vitest';
import { login, logout } from '../src/features/auth/api/authApi';
import { getAccessToken, HttpError } from '../src/lib/http';
import { api, ApiError, getSession, setApiSession } from '../src/shared/api/client';
import { accessApi } from '../src/modules/control-de-accesos/api';
import { grantView } from '../src/modules/control-de-accesos/types';
import { toApiDateTime } from '../src/shared/format';
import { AccessGrant, ErrorEnvelope, LoginResponse, MembershipsResponse, Ok, QrSystemStatus } from './support/contract';
import { ALTO_DEL_BOSQUE, ANA, DEMO_PASSWORD, LOS_PINOS, signInAs, tap, unique, windowFromNow } from './support/harness';

const apiError = (p: Promise<unknown>) => p.then(() => { throw new Error('se esperaba un error'); }, (e: unknown) => e as ApiError);

async function createVisit(visitorName: string, startMin = -1, endMin = 120, extra: Record<string, unknown> = {}) {
  const s = getSession()!;
  const w = windowFromNow(startMin, endMin);
  return accessApi.createGrant({
    unit_id: s.unitId, method: 'QR', visitor_type: 'VISITOR', visitor_name: visitorName,
    valid_from: toApiDateTime(w.from.day, w.from.time), valid_until: toApiDateTime(w.until.day, w.until.time), ...extra,
  });
}

describe('S3 · conectividad', () => {
  it('S3-01 el front alcanza el gateway: /healthz responde y una ruta desconocida la contesta el propio gateway (404 RES_001)', async () => {
    const health = await fetch(`${inject('gatewayUrl')}/healthz`);
    expect(health.status).toBe(200);

    const wire = tap();
    const err = await apiError(api('/no-existe', { auth: false }));
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 404, code: 'RES_001' });
    expect(ErrorEnvelope.parse(wire.last('/no-existe')!.responseBody)).toBeTruthy();
  });
});

describe('S3 · autenticación a través del gateway (contrato del consumidor)', () => {
  it('S3-02 login(): el gateway devuelve { user, tokens } y luego las membresías; el front arma la identidad', async () => {
    const wire = tap();
    const identity = await login('  ANA.Garcia@demo.test ', DEMO_PASSWORD, false);

    const sent = wire.last('/auth/login')!;
    expect(sent.requestBody).toMatchObject({ email: 'ana.garcia@demo.test' });
    expect(sent.status).toBe(200);
    LoginResponse.parse(sent.responseBody);

    const members = wire.last('/me/memberships')!;
    expect(members.requestHeaders.authorization).toBe(`Bearer ${getAccessToken()}`);
    MembershipsResponse.parse(members.responseBody);

    expect(identity.complexes).toEqual([expect.objectContaining({ id: LOS_PINOS, role: 'RESIDENT', unitName: 'A-101' })]);
  });

  it('S3-03 credenciales inválidas: 401 del gateway → HttpError 401 y ningún token guardado', async () => {
    const wire = tap();
    const err = await login(ANA, 'clave-incorrecta-123', false).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(HttpError);
    expect(err).toMatchObject({ status: 401 });
    expect(wire.last('/auth/login')!.status).toBe(401);
    expect(wire.exchanges.some((e) => e.path.endsWith('/me/memberships'))).toBe(false);
    expect(getAccessToken()).toBeNull();
  });

  it('S3-04 ruta protegida sin token: 401 AUTH_001 en el sobre de error y el front emite session-expired', async () => {
    const expired = vi.fn();
    window.addEventListener('superapp:session-expired', expired);
    const wire = tap();
    const err = await apiError(api('/access/qr-system', { auth: false }));
    window.removeEventListener('superapp:session-expired', expired);

    expect(err).toMatchObject({ status: 401, code: 'AUTH_001' });
    ErrorEnvelope.parse(wire.last('/access/qr-system')!.responseBody);
  });

  it('S3-05 sesión cerrada: después de logout el gateway rechaza el token viejo (401) y el front limpia la sesión', async () => {
    const s = await signInAs(ANA);
    await api('/access/qr-system');
    await logout(false);

    setApiSession(s); // el token quedó guardado en una pestaña vieja
    const expired = vi.fn();
    window.addEventListener('superapp:session-expired', expired);
    const err = await apiError(api('/access/qr-system'));
    window.removeEventListener('superapp:session-expired', expired);

    expect(err).toMatchObject({ status: 401, code: 'AUTH_001' });
    expect(getSession()).toBeNull();
    expect(expired).toHaveBeenCalledTimes(1);
  });
});

describe('S3 · cabeceras de tenant (X-Complex-ID)', () => {
  it('S3-06 con sesión, cada petición cruza con Bearer y X-Complex-ID, y la respuesta cumple el contrato', async () => {
    const s = await signInAs(ANA);
    const wire = tap();
    const status = await api('/access/qr-system');

    const ex = wire.last('/access/qr-system')!;
    expect(ex.requestHeaders).toMatchObject({ authorization: `Bearer ${s.token}`, 'x-complex-id': LOS_PINOS });
    Ok(QrSystemStatus).parse(ex.responseBody);
    expect(QrSystemStatus.parse(status).available).toBe(true);
  });

  it.each([
    ['S3-07a conjunto ajeno → 403 PERM_003 y la sesión se conserva', ALTO_DEL_BOSQUE, 403, 'PERM_003'],
    ['S3-07b X-Complex-ID mal formado → 422 VAL_004', 'no-es-un-uuid', 422, 'VAL_004'],
  ])('%s', async (_id, complexId, status, code) => {
    const s = await signInAs(ANA);
    setApiSession({ ...s, complexId });
    const wire = tap();
    const err = await apiError(api('/access/qr-system'));
    expect(err).toMatchObject({ status, code });
    ErrorEnvelope.parse(wire.last('/access/qr-system')!.responseBody);
    expect(getSession()?.token).toBe(s.token);
  });
});

describe('S3 · datos y límites a través del conector (crear pase)', () => {
  it('S3-08 crear pase: 201 con AccessGrant válido; las fechas cruzan sin cambiar de instante y el front lo ve "active"', async () => {
    await signInAs(ANA);
    const name = unique('Visita S3-08');
    const wire = tap();
    const grant = await createVisit(name);

    const ex = wire.last('/access-grants')!;
    expect(ex.status).toBe(201);
    const body = Ok(AccessGrant).parse(ex.responseBody);
    const sent = ex.requestBody as { valid_from: string; valid_until: string };
    expect(Date.parse(body.data.valid_from!)).toBe(Date.parse(sent.valid_from));
    expect(Date.parse(body.data.valid_until)).toBe(Date.parse(sent.valid_until));
    expect(grantView(grant)).toBe('active');

    // Del otro lado del conector: el pase quedó guardado tal cual.
    const stored = await accessApi.getGrant(grant.id);
    expect(stored).toMatchObject({ id: grant.id, visitor_name: name, status: 'ACTIVE', method: 'QR' });
  });

  it('S3-09 zona horaria: una hora local de Bogotá (UTC−5) llega como el mismo instante UTC', async () => {
    await signInAs(ANA);
    const tomorrow = new Date(Date.now() + 24 * 3600e3);
    const day = `${tomorrow.getFullYear()}-${String(tomorrow.getMonth() + 1).padStart(2, '0')}-${String(tomorrow.getDate()).padStart(2, '0')}`;
    const grant = await accessApi.createGrant({
      unit_id: getSession()!.unitId, method: 'QR', visitor_type: 'GUEST', visitor_name: unique('Visita S3-09'),
      valid_from: toApiDateTime(day, '08:00'), valid_until: toApiDateTime(day, '10:30'),
    });
    expect(new Date(grant.valid_from!).toISOString()).toBe(new Date(`${day}T13:00:00Z`).toISOString());
    expect(new Date(grant.valid_until!).toISOString()).toBe(new Date(`${day}T15:30:00Z`).toISOString());
    expect(grantView(grant)).toBe('upcoming');
  });

  it.each([
    ['S3-10a visitor_name de 200 caracteres (límite) → 201', 200, 201],
    ['S3-10b visitor_name de 201 caracteres → 422 con el detalle del campo', 201, 422],
  ])('%s', async (_id, length, status) => {
    await signInAs(ANA);
    const wire = tap();
    const result = await createVisit('x'.repeat(length)).then(() => null, (e: unknown) => e as ApiError);
    expect(wire.last('/access-grants')!.status).toBe(status);
    if (status === 422) {
      expect(result).toMatchObject({ status: 422, code: 'VAL_001' });
      expect(result!.details).toHaveProperty('field_errors.visitor_name');
      ErrorEnvelope.parse(wire.last('/access-grants')!.responseBody);
    } else {
      expect(result).toBeNull();
    }
  });

  // Defecto conocido (hallazgo H-S3-1): el input del front permite 200 CARACTERES (maxLength=200),
  // pero control-de-accesos cuenta 200 BYTES. 101 "ñ" = 101 caracteres = 202 bytes en UTF-8.
  // it.fails: la prueba afirma el contrato del front y hoy falla; pasará a rojo cuando se corrija.
  it.fails('S3-10c [defecto conocido] 101 "ñ" (101 caracteres, 202 bytes) caben en el front y deberían aceptarse', async () => {
    await signInAs(ANA);
    await createVisit('ñ'.repeat(101));
  });

  it.each([
    ['S3-11a valid_until en el pasado → 422 valid_until', -10, -2],
    ['S3-11b valid_from igual a valid_until (límite) → 422 valid_until', 30, 30],
  ])('%s', async (_id, start, end) => {
    await signInAs(ANA);
    const err = await apiError(createVisit(unique('Visita S3-11'), start, end));
    expect(err).toMatchObject({ status: 422, code: 'VAL_001' });
    expect(err.details).toHaveProperty('field_errors.valid_until');
  });

  it('S3-12 cuerpo mayor a 1 MiB: el gateway lo corta con 413 SYS_003 antes de llegar a control-de-accesos', async () => {
    await signInAs(ANA);
    const wire = tap();
    const err = await apiError(createVisit(unique('Visita S3-12'), -1, 60, { details: 'x'.repeat(1_100_000) }));
    expect(err).toMatchObject({ status: 413, code: 'SYS_003' });
    ErrorEnvelope.parse(wire.last('/access-grants')!.responseBody);
  });
});
