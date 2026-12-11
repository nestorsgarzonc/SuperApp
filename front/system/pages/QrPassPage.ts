import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';

/** HH:MM en la zona del navegador de las pruebas (America/Bogota). */
export const hmBogota = (d: Date) =>
  new Intl.DateTimeFormat('en-GB', { timeZone: 'America/Bogota', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(d);

/** Fecha AAAA-MM-DD en Bogotá. */
export const bogotaDay = (d: Date) => new Intl.DateTimeFormat('en-CA', { timeZone: 'America/Bogota' }).format(d);

export type QrForm = {
  visitorName: string;
  type?: 'Visita' | 'Domicilio' | 'Personal técnico' | 'Contratista' | 'Invitado';
  day?: string; // AAAA-MM-DD
  from?: string; // HH:MM
  until?: string; // HH:MM
};

export type QrOutcome =
  | { created: true; code: string; name: string; info: string; window: string; status: string }
  | { created: false; errors: string[] };

/**
 * F2 · El residente crea un pase QR desde "Nueva autorización" y lee lo que
 * muestra el pase o los mensajes del formulario. Solo se mira la pantalla.
 */
export class QrPassPage {
  readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  private input(label: string): Locator {
    return this.page.locator('.field').filter({ has: this.page.locator('label', { hasText: new RegExp(`^${label}$`) }) }).locator('input, select');
  }

  get nameInput(): Locator {
    return this.page.getByPlaceholder('Juan Pérez');
  }

  get notYetValidNotice(): Locator {
    return this.page.getByText(/aún no estará vigente/);
  }

  async open() {
    await this.page.getByRole('link', { name: 'Inicio' }).first().click();
    await this.page.getByRole('link', { name: 'Accesos' }).first().click();
    await this.page.getByRole('link', { name: /Nueva autorización/ }).click();
    await expect(this.page.getByRole('heading', { name: 'Nueva autorización' })).toBeVisible();
  }

  /** Abre el formulario con "Pase con QR" y lo llena; lo que no se da queda por defecto. */
  async fill(f: QrForm) {
    await this.open();
    await this.page.getByRole('radio', { name: 'Pase con QR' }).click();
    await this.nameInput.fill(f.visitorName);
    if (f.type) await this.input('Tipo de acceso').selectOption({ label: f.type });
    if (f.day) await this.input('Fecha').fill(f.day);
    if (f.from) await this.input('Hora inicio').fill(f.from);
    if (f.until) await this.input('Hora fin').fill(f.until);
  }

  /** Pulsa "Generar pase" y espera lo primero que se vea: el pase o los errores. */
  async submit(): Promise<QrOutcome> {
    await this.page.getByRole('button', { name: 'Generar pase' }).click();
    const pass = this.page.getByRole('heading', { name: 'Pase de acceso' });
    const errors = this.page.locator('.field .err, .alert.red');
    await expect(pass.or(errors.first())).toBeVisible();
    if (await pass.isVisible()) {
      const card = this.page.locator('.card.pass');
      await expect(card.getByRole('img', { name: /^Código QR de / })).toBeVisible();
      const code = ((await card.locator('.code').first().textContent()) ?? '').replace(/^Código:\s*/, '').trim();
      return {
        created: true,
        code,
        name: ((await card.locator('h2').textContent()) ?? '').trim(),
        info: ((await card.locator('h2 + .s').textContent()) ?? '').trim(),
        window: ((await card.locator('.kv b').filter({ hasText: '–' }).first().textContent()) ?? '').trim(),
        status: ((await card.getByText(/^(✓ Activa|▲ Pendiente|Usada|Vencida|✕ Revocada)$/).first().textContent()) ?? '').trim(),
      };
    }
    return { created: false, errors: (await errors.allTextContents()).map((e) => e.trim()) };
  }

  /** Pestaña de "Accesos" en la que aparece el pase, o null si no aparece en ninguna. */
  async tabOf(visitorName: string): Promise<string | null> {
    for (const tab of ['Activas', 'Próximas', 'Usadas', 'Vencidas'] as const) {
      await this.page.getByRole('link', { name: 'Inicio' }).first().click();
      await this.page.getByRole('link', { name: 'Accesos' }).first().click();
      await this.page.getByRole('tab', { name: new RegExp(`^${tab}`) }).click();
      await expect(this.page.locator('.list, .empty').first()).toBeVisible();
      if (await this.page.getByText(visitorName, { exact: true }).count()) return tab;
    }
    return null;
  }
}

/**
 * F2-13: simula la caída del sistema QR o lo restablece. Es la misma herramienta
 * de desarrollo del panel 🛠 (PUT /api/v1/dev/qr-system), llamada por el gateway con
 * el token de Ana, porque el panel solo aparece con el inicio de sesión de
 * desarrollo. Solo prepara el entorno: el veredicto se sigue leyendo en la pantalla.
 */
export async function setQrSystem(request: APIRequestContext, mode: 'DOWN' | 'UP') {
  const login = await request.post('/api/v1/auth/login', { data: { email: 'ana.garcia@demo.test', password: 'Demo-Pass-2026!' } });
  expect(login.status()).toBe(200);
  const auth = { Authorization: `Bearer ${(await login.json()).tokens.access_token as string}` };
  const me = await request.get('/api/v1/me/memberships', { headers: auth });
  const headers = { ...auth, 'X-Complex-ID': (await me.json()).data.memberships[0].complex_id as string };
  const put = await request.put('/api/v1/dev/qr-system', { headers, data: { mode } });
  expect(put.status(), 'la ruta de desarrollo del sistema QR debe existir (ENV=development)').toBe(200);
  if (mode === 'UP') {
    const reset = await request.post('/api/v1/dev/qr-system/reset', { headers });
    expect(reset.status()).toBe(200);
  }
}
