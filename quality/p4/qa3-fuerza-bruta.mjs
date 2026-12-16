// QA-3 · Seguridad: adivinar la contraseña de un residente (explotación de debilidades).
//
//   node quality/p4/qa3-fuerza-bruta.mjs          # 2 ataques de 125 s, 5 intentos/s
//   SECONDS_PER_ATTACK=65 node quality/p4/qa3-fuerza-bruta.mjs
//
// Medida de respuesta: intentos de contraseña que el sistema llega a evaluar
// (401 = contraseña revisada y rechazada) contra UNA cuenta. Cada ataque dura
// 125 s (dos ventanas del rate limit de 60 s): si en ese lapso se evalúan más
// de 100, la tasa por hora también supera 100.
// Umbral (OWASP ASVS 4.0.3, V2.2.1): no más de 100 intentos fallidos por hora
// por cuenta. Además, si la contraseña real está en la lista del atacante, el
// ataque no debe lograr iniciar sesión.
//
// Ataques (el modelo de ataque está en el documento, sección 4):
//   A · un solo origen, por nginx (http://localhost:3000)
//   B · el mismo atacante va directo al gateway (:8080) y cambia X-Forwarded-For
//       en cada intento, como haría una red de bots con muchas IP
// Antes de B se vacía Redis: cada ataque empieza con los contadores en cero.
// En los dos, el intento REAL_AT (500) usa la contraseña real: si el sistema la
// evalúa, el atacante obtiene una sesión. Eso confirma el exploit.
import { writeFileSync, mkdirSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const SECONDS = Number(process.env.SECONDS_PER_ATTACK ?? 125);
const PER_SECOND = Number(process.env.PER_SECOND ?? 5);
const REAL_AT = Number(process.env.REAL_AT ?? 500);
const VICTIM = process.env.VICTIM ?? 'pedro.gomez@demo.test';
const REAL_PASSWORD = 'Demo-Pass-2026!';
const FRONT = process.env.FRONT_URL ?? 'http://localhost:3000';
const GATEWAY = process.env.GATEWAY_URL ?? 'http://localhost:8080';
const here = dirname(fileURLToPath(import.meta.url));
const results = process.env.RESULTS ?? join(here, 'results');
const name = process.env.NAME ?? 'qa3';

async function attempt(base, password, spoofIp) {
  const headers = { 'Content-Type': 'application/json' };
  if (spoofIp) headers['X-Forwarded-For'] = spoofIp;
  const res = await fetch(`${base}/api/v1/auth/login`, {
    method: 'POST', headers, body: JSON.stringify({ email: VICTIM, password }),
  });
  await res.arrayBuffer();
  return res.status;
}

const ip = (i) => `203.0.${Math.floor(i / 250) % 250}.${(i % 250) + 1}`;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function run(label, base, { spoof }) {
  const started = Date.now();
  const counts = {};
  let firstBlocked = null;
  let breached = null;
  let i = 0;
  while (Date.now() - started < SECONDS * 1000) {
    i++;
    const next = started + (i * 1000) / PER_SECOND;
    const pw = i === REAL_AT ? REAL_PASSWORD : `adivinanza-${i}`;
    const status = await attempt(base, pw, spoof ? ip(i) : undefined);
    counts[status] = (counts[status] ?? 0) + 1;
    if (status === 429 && firstBlocked === null) firstBlocked = i;
    if (status === 200 && breached === null) breached = i;
    await sleep(Math.max(0, next - Date.now()));
  }
  const evaluated = counts[401] ?? 0;
  const seconds = (Date.now() - started) / 1000;
  return {
    ataque: label, intentos: i, evaluados_401: evaluated, bloqueados_429: counts[429] ?? 0,
    otros: Object.fromEntries(Object.entries(counts).filter(([s]) => !['401', '429', '200'].includes(s))),
    primer_bloqueo_en: firstBlocked, sesion_obtenida_en: breached, segundos: Number(seconds.toFixed(1)),
    veredicto: evaluated <= 100 && breached === null ? 'PASA' : 'NO PASA',
  };
}

async function main() {
  const out = [];
  out.push(await run('A · un origen, por nginx', FRONT, { spoof: false }));
  // Ataques independientes: B empieza sin los contadores que dejó A (límite
  // por IP y bloqueo de la cuenta), así su veredicto no depende del de A.
  execFileSync('docker', ['compose', 'exec', '-T', 'redis', 'redis-cli', 'FLUSHDB'], { stdio: 'ignore' });
  out.push(await run('B · directo al gateway, X-Forwarded-For distinto', GATEWAY, { spoof: true }));
  console.table(out.map(({ otros, ...r }) => r));
  // Efecto colateral: ¿la víctima puede entrar con su contraseña después del ataque?
  const legit = await attempt(FRONT, REAL_PASSWORD, undefined);
  const legitOther = await attempt(GATEWAY, REAL_PASSWORD, '198.51.100.7');
  console.log(`después del ataque, la víctima inicia sesión: por nginx → ${legit}, desde otra IP → ${legitOther}`);
  mkdirSync(results, { recursive: true });
  writeFileSync(join(results, `${name}.json`), JSON.stringify({ victim: VICTIM, out, legit, legitOther }, null, 2));
  const pass = out.every((r) => r.veredicto === 'PASA');
  console.log(`\nVeredicto global: ${pass ? 'PASA' : 'NO PASA'}`);
  process.exitCode = pass ? 0 : 1;
}

main();
