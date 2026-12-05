/**
 * Entorno efímero para S3 y los flujos: el gateway, auth, control-de-accesos,
 * notificaciones, Postgres y Redis reales, construidos desde docker-compose.yml
 * del repositorio. Testcontainers usa un nombre de proyecto aleatorio (volúmenes
 * propios, base de datos nueva en cada corrida) y los puertos publicados se
 * piden en 0, así que el sistema operativo asigna uno libre: no hay direcciones
 * ni puertos fijos en las pruebas.
 */
import path from 'node:path';
import { DockerComposeEnvironment, Wait, type StartedDockerComposeEnvironment } from 'testcontainers';
import type { TestProject } from 'vitest/node';

declare module 'vitest' {
  export interface ProvidedContext {
    gatewayUrl: string;
  }
}

let env: StartedDockerComposeEnvironment | undefined;

export async function setup(project: TestProject) {
  const repoRoot = path.resolve(__dirname, '../../..');
  env = await new DockerComposeEnvironment(repoRoot, 'docker-compose.yml')
    .withBuild()
    .withEnvironment({
      GATEWAY_PORT: '0',
      POSTGRES_PORT: '0',
      FRONT_PORT: '0',
      WITH_DEMO_DATA: '1',
      // Varias pruebas inician sesión seguidas: el límite público por IP no es el objeto de S3.
      RATE_LIMIT_PUBLIC_PER_MIN: '1000',
    })
    .withWaitStrategy('api-gateway-1', Wait.forHealthCheck())
    .withStartupTimeout(600_000)
    .up(['api-gateway']);

  const gateway = env.getContainer('api-gateway-1');
  const url = `http://${gateway.getHost()}:${gateway.getMappedPort(8080)}`;
  project.provide('gatewayUrl', url);
  console.log(`[integration] gateway en ${url}`);
}

export async function teardown() {
  await env?.down({ removeVolumes: true });
}
