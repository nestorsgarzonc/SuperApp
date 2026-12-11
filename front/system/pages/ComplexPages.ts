import { expect, type Page } from '@playwright/test';

/**
 * F1 · Elegir el conjunto activo. Pantalla "¿A qué conjunto quieres ingresar?"
 * (solo aparece con 2 o más membresías) y lo que el conjunto elegido deja a la
 * vista: chip o selector del conjunto, subtítulo del rol y menú lateral.
 */
export class ComplexPage {
  readonly page: Page;
  constructor(page: Page) {
    this.page = page;
  }

  /** Inicia sesión por la UI sin elegir conjunto (LoginPage.signIn ya lo elige). */
  async startLogin(email: string, password: string) {
    await this.page.goto('/login');
    await this.page.getByLabel('Correo electrónico').fill(email);
    await this.page.getByLabel('Contraseña', { exact: true }).fill(password);
    await this.page.getByRole('button', { name: /iniciar sesión/i }).click();
  }

  get heading() { return this.page.getByRole('heading', { name: /a qué conjunto quieres ingresar/i }); }
  get options() { return this.page.getByRole('radio'); }
  get continueButton() { return this.page.getByRole('button', { name: /continuar/i }); }
  get home() { return this.page.getByRole('link', { name: 'Inicio', exact: true }); }

  async choose(complexName: string) {
    await this.page.getByRole('radio', { name: new RegExp(complexName) }).click();
    await this.continueButton.click();
    await expect(this.home).toBeVisible();
  }

  /** Selector del conjunto activo en la barra superior (existe con 2+ membresías). */
  get switcher() { return this.page.getByLabel('Conjunto activo'); }
  get chip() { return this.page.locator('.topbar .chip'); }

  async activeComplex(): Promise<string> {
    if (await this.switcher.count()) return (await this.switcher.locator('option:checked').textContent()) ?? '';
    return (await this.chip.first().textContent()) ?? '';
  }

  async switchTo(complexName: string) {
    const value = await this.switcher.locator('option', { hasText: complexName }).getAttribute('value');
    await this.switcher.selectOption(value!);
  }

  link(name: string) { return this.page.getByRole('link', { name, exact: true }); }
  /** Subtítulo del rol junto al nombre ("Residente", "Portería", "Administración"). */
  get roleLabel() { return this.page.locator('.topbar .who small'); }
}
