/**
 * Datos demo que usan las pruebas de sistema. Los carga el despliegue
 * (WITH_DEMO_DATA=1) y las pruebas solo los leen. Están aparte de fixtures.ts
 * para que el criterio de entrada (global-setup.ts) pueda comprobarlos sin
 * importar Playwright Test.
 */
export const DEMO_PASSWORD = 'Demo-Pass-2026!';
export const USERS = {
  pedro: 'pedro.gomez@demo.test', // residente B-201, Alto del Bosque
  marta: 'marta.ruiz@demo.test', // guardia, Alto del Bosque
  andres: 'andres.vega@demo.test', // residente en Los Pinos (A-102) y guardia en Alto del Bosque
  sofia: 'sofia.diaz@demo.test', // residente en Los Pinos (A-102) y en Alto del Bosque
  luis: 'luis.mora@demo.test', // guardia, Los Pinos
  ana: 'ana.garcia@demo.test', // residente A-101, Los Pinos (F1)
  carlos: 'carlos.rojas@demo.test', // administrador, Los Pinos (F1)
} as const;
export const ALTO_DEL_BOSQUE = 'Alto del Bosque';
export const LOS_PINOS = 'Los Pinos';
