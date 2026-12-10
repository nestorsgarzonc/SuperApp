import { expect, type Page } from '@playwright/test';

export interface GateOutcome {
  valid: boolean;
  /** Motivo que la portería le muestra al guardia (vacío si el pase es válido). */
  reason: string;
}

/**
 * Pantalla "Validar pase" de portería. `prepare*` deja el código escrito y
 * `submit` pulsa "Validar pase" y espera el resultado visible; así varias
 * porterías pueden pulsar al mismo tiempo.
 */
export class GatePage {
  private readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  async open() {
    await this.page.getByRole('link', { name: 'Validar' }).first().click();
    await expect(this.page.getByRole('heading', { name: 'Validar pase' })).toBeVisible();
  }

  async prepareQr(code: string) {
    await this.open();
    await this.page.getByRole('tab', { name: 'Código QR' }).click();
    await this.page.getByPlaceholder('SA-7K29-4QX1').fill(code);
  }

  async prepareDocument(document: string) {
    await this.open();
    await this.page.getByRole('tab', { name: /Documento/ }).click();
    await this.page.getByPlaceholder('1.020.345.678').fill(document);
  }

  async submit(): Promise<GateOutcome> {
    await this.page.getByRole('button', { name: 'Validar pase' }).click();
    const ok = this.page.getByRole('heading', { name: '✓ Pase válido' });
    const bad = this.page.getByRole('heading', { name: '✕ Pase no válido' });
    // Espera por una condición observable: aparece uno de los dos resultados.
    await expect(ok.or(bad)).toBeVisible();
    if (await ok.isVisible()) return { valid: true, reason: '' };
    const reason = this.page.getByTestId('reject-reason');
    return { valid: false, reason: (await reason.count()) ? ((await reason.textContent()) ?? '').trim() : 'sin motivo' };
  }
}

/** Pulsa "Validar pase" en todas las porterías a la vez. */
export const submitTogether = (gates: GatePage[]) => Promise.all(gates.map((g) => g.submit()));
