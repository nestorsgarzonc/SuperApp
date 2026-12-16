// Carga de "hora pico" para QA-1 (rendimiento) y QA-2 (disponibilidad).
//
// Un flujo = el residente crea un pase QR, la portería de su conjunto lo valida
// y el residente vuelve a abrir la lista de pases de su unidad: 3 peticiones a
// través del API gateway, como las hace la UI.
//
// Variables (todas opcionales):
//   RATE      flujos por segundo en la fase medida (por defecto 5 = 15 req/s)
//   DURATION  duración de la fase medida (por defecto 2m)
//   WARMUP    calentamiento a RATE/2, fuera del veredicto (por defecto 30s)
//   FAULT_AT, FAULT_FOR  segundos desde el inicio de la fase medida en que se
//             inyecta la falla y cuánto dura (solo etiquetan las peticiones con
//             phase=antes|durante|despues; la falla la inyecta el script de shell)
//   RUN_TAG   prefijo de los nombres de visitante (el reset borra P4-*)
import http from 'k6/http';
import { check } from 'k6';
import { Rate, Counter } from 'k6/metrics';

const BASE = __ENV.BASE_URL || 'http://api-gateway:8080/api/v1';
const RATE = Number(__ENV.RATE || 5);
const DURATION = __ENV.DURATION || '2m';
const WARMUP = __ENV.WARMUP || '30s';
const RUN_TAG = __ENV.RUN_TAG || `P4-${Date.now()}`;
const FAULT_AT = Number(__ENV.FAULT_AT || -1);
const FAULT_FOR = Number(__ENV.FAULT_FOR || 0);
const P95_MS = Number(__ENV.P95_MS || 500);
const PASSWORD = 'Demo-Pass-2026!';
const ALTO = 'Alto del Bosque';
const PINOS = 'Los Pinos';

// Residente → portería del mismo conjunto. Ningún usuario aparece dos veces,
// así ninguno pasa el límite por usuario del gateway (300/min) con RATE ≤ 7.
const PAIRS = [
  { resident: 'pedro.gomez@demo.test', guard: 'marta.ruiz@demo.test', complex: ALTO },
  { resident: 'sofia.diaz@demo.test', guard: 'andres.vega@demo.test', complex: ALTO },
  { resident: 'ana.garcia@demo.test', guard: 'luis.mora@demo.test', complex: PINOS },
];

export const errors = new Rate('flujo_errores');
export const rateLimited = new Counter('respuestas_429');

const measured = `{scenario:medicion`;
export const options = {
  discardResponseBodies: false,
  scenarios: {
    calentamiento: {
      executor: 'constant-arrival-rate', rate: Math.max(1, Math.round(RATE / 2)), timeUnit: '1s',
      duration: WARMUP, preAllocatedVUs: 20, maxVUs: 200, tags: { phase: 'calentamiento' },
    },
    medicion: {
      executor: 'constant-arrival-rate', rate: RATE, timeUnit: '1s', duration: DURATION,
      startTime: WARMUP, preAllocatedVUs: 40, maxVUs: 400,
    },
  },
  thresholds: {
    [`http_req_duration${measured},op:crear}`]: [`p(95)<${P95_MS}`],
    [`http_req_duration${measured},op:validar}`]: [`p(95)<${P95_MS}`],
    [`http_req_duration${measured},op:listar}`]: [`p(95)<${P95_MS}`],
    [`flujo_errores${measured}}`]: ['rate<0.01'],
  },
  summaryTrendStats: ['avg', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
};

// QA-2: veredicto por fase. Durante la falla ninguna validación puede fallar
// y la latencia de validar sigue bajo el umbral.
if (FAULT_AT >= 0) {
  for (const phase of ['antes', 'durante', 'despues']) {
    options.thresholds[`http_req_duration${measured},op:validar,phase:${phase}}`] = [`p(95)<${P95_MS}`];
    options.thresholds[`flujo_errores${measured},op:validar,phase:${phase}}`] = ['rate==0'];
    options.thresholds[`flujo_errores${measured},op:crear,phase:${phase}}`] = ['rate==0'];
    options.thresholds[`http_req_duration${measured},op:crear,phase:${phase}}`] = [`p(95)<${P95_MS}`];
  }
}

function json(body) {
  return { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
}

export function setup() {
  const sessions = {};
  const login = (email) => {
    if (sessions[email]) return sessions[email];
    const r = http.post(`${BASE}/auth/login`, JSON.stringify({ email, password: PASSWORD }), json({}));
    if (r.status !== 200) throw new Error(`login ${email}: ${r.status} ${r.body}`);
    const token = r.json('tokens.access_token');
    const m = http.get(`${BASE}/me/memberships`, { headers: { Authorization: `Bearer ${token}` } });
    sessions[email] = { token, memberships: m.json('data.memberships') };
    return sessions[email];
  };
  const pairs = PAIRS.map((p) => {
    const res = login(p.resident);
    const guard = login(p.guard);
    const mine = res.memberships.find((m) => m.complex_name.includes(p.complex) && m.unit_id);
    return {
      complexId: mine.complex_id, unitId: mine.unit_id,
      resident: res.token, guard: guard.token,
    };
  });
  return { pairs, start: Date.now() + parseDuration(WARMUP) * 1000 };
}

function parseDuration(d) {
  const m = /^(\d+)(s|m)$/.exec(d);
  return m ? Number(m[1]) * (m[2] === 'm' ? 60 : 1) : 0;
}

function phaseOf(start) {
  if (FAULT_AT < 0) return undefined;
  const t = (Date.now() - start) / 1000;
  if (t < FAULT_AT) return 'antes';
  if (t < FAULT_AT + FAULT_FOR) return 'durante';
  return 'despues';
}

export default function (data) {
  const p = data.pairs[(__ITER + __VU) % data.pairs.length];
  const phase = phaseOf(data.start);
  const tags = (op) => (phase ? { op, phase } : { op });
  const auth = (token) => ({
    Authorization: `Bearer ${token}`, 'X-Complex-ID': p.complexId, 'Content-Type': 'application/json',
  });
  const ok = (res, op, extra = true) => {
    if (res.status === 429) rateLimited.add(1, tags(op));
    const good = res.status >= 200 && res.status < 300 && extra;
    errors.add(!good, tags(op));
    return good;
  };

  const validUntil = new Date(Date.now() + 2 * 3600 * 1000).toISOString();
  const created = http.post(`${BASE}/access-grants`, JSON.stringify({
    unit_id: p.unitId, method: 'QR', visitor_type: 'VISITOR',
    visitor_name: `${RUN_TAG}-${__VU}-${__ITER}`, valid_until: validUntil,
  }), { headers: auth(p.resident), tags: tags('crear') });
  if (!ok(created, 'crear')) return;
  const code = created.json('data.qr_code_hash');

  const validated = http.post(`${BASE}/access-grants/validate`, JSON.stringify({
    complex_id: p.complexId, method: 'QR', qr_code: code,
  }), { headers: auth(p.guard), tags: tags('validar') });
  ok(validated, 'validar', validated.status === 200 && validated.json('data.valid') === true);
  check(validated, { 'portería: pase válido': (r) => r.status === 200 && r.json('data.valid') === true });

  const listed = http.get(`${BASE}/units/${p.unitId}/access-grants`, {
    headers: auth(p.resident), tags: tags('listar'),
  });
  ok(listed, 'listar');
}
