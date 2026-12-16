// Sonda de disponibilidad por servicio, para QA-6 (despliegue) y QA-4.
// Cada 250 ms pide una ruta autenticada de cada microservicio a través del
// gateway, con un usuario distinto por servicio (no toca el rate limit).
// Corre hasta recibir SIGTERM y escribe, por servicio, peticiones, fallas y
// la ventana sin servicio (primera a última falla).
//   node quality/p4/sonda.mjs results/sonda.json
import { writeFileSync } from 'node:fs';

const GATEWAY = process.env.GATEWAY_URL ?? 'http://localhost:8080';
const PASSWORD = 'Demo-Pass-2026!';
const out = process.argv[2] ?? 'sonda.json';
const TARGETS = {
  auth: { email: 'carlos.rojas@demo.test', path: '/api/v1/users/me' },
  'control-de-accesos': { email: 'luis.mora@demo.test', path: '/api/v1/me/memberships' },
  // Ana es residente de Los Pinos: notificaciones exige el conjunto activo.
  notificaciones: {
    email: 'ana.garcia@demo.test', path: '/api/v1/notifications/users/me/notifications?limit=1',
    complex: '00000000-0000-0000-0000-000000000001',
  },
};

async function login(email) {
  const r = await fetch(`${GATEWAY}/api/v1/auth/login`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email, password: PASSWORD }),
  });
  if (r.status !== 200) throw new Error(`login ${email}: ${r.status}`);
  return (await r.json()).tokens.access_token;
}

const stats = {};
let running = true;
process.on('SIGTERM', () => { running = false; });
process.on('SIGINT', () => { running = false; });

async function probe(name, { token, path, complex }) {
  const headers = { Authorization: `Bearer ${token}` };
  if (complex) headers['X-Complex-ID'] = complex;
  const s = (stats[name] = { peticiones: 0, fallas: 0, primera_falla: null, ultima_falla: null, codigos: {} });
  while (running) {
    const t = Date.now();
    let code;
    try {
      const r = await fetch(`${GATEWAY}${path}`, { headers, signal: AbortSignal.timeout(5000) });
      await r.arrayBuffer();
      code = r.status;
    } catch {
      code = 'sin respuesta';
    }
    s.peticiones++;
    s.codigos[code] = (s.codigos[code] ?? 0) + 1;
    if (code !== 200) {
      s.fallas++;
      s.primera_falla ??= t;
      s.ultima_falla = t;
    }
    await new Promise((r) => setTimeout(r, Math.max(0, 250 - (Date.now() - t))));
  }
}

const tokens = await Promise.all(Object.values(TARGETS).map((t) => login(t.email)));
console.log('[sonda] lista');
await Promise.all(Object.entries(TARGETS).map(([name, t], i) => probe(name, { ...t, token: tokens[i] })));
for (const s of Object.values(stats)) {
  s.ventana_sin_servicio_s = s.primera_falla ? Number(((s.ultima_falla - s.primera_falla) / 1000 + 0.25).toFixed(2)) : 0;
}
writeFileSync(out, JSON.stringify(stats, null, 2));
console.table(Object.fromEntries(Object.entries(stats).map(([k, v]) => [k, { peticiones: v.peticiones, fallas: v.fallas, 'sin servicio (s)': v.ventana_sin_servicio_s }])));
