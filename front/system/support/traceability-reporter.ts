/**
 * Reporte de trazabilidad: requisito → casos de prueba → veredictos.
 * Cada prueba declara sus requisitos con etiquetas (`tag: ['@FR-5.1']`) y su
 * ID al inicio del título. Veredictos: PASA, NO PASA o NO CONCLUYENTE (sistema no
 * disponible). Se imprime al final y se guarda en system/report/trazabilidad.md,
 * con la versión bajo prueba y el entorno de la corrida.
 */
import { execSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { FullConfig, FullResult, Reporter, TestCase, TestResult } from '@playwright/test/reporter';

/** Commit del checkout desde el que se corre (y se desplegó). SUT_COMMIT lo reemplaza. */
function versionUnderTest(): string {
  if (process.env.SUT_COMMIT) return process.env.SUT_COMMIT;
  try {
    const git = (cmd: string) => execSync(`git ${cmd}`, { stdio: ['ignore', 'pipe', 'ignore'] }).toString().trim();
    const dirty = git('status --porcelain --untracked-files=no') ? ' (con cambios sin commit)' : '';
    return `${git('rev-parse --abbrev-ref HEAD')} ${git('rev-parse --short HEAD')}${dirty}`;
  } catch {
    return 'desconocida (sin git; usar SUT_COMMIT)';
  }
}

type Verdict = 'PASA' | 'NO PASA' | 'NO CONCLUYENTE' | 'OMITIDA';

export default class TraceabilityReporter implements Reporter {
  private rows: { id: string; title: string; reqs: string[]; verdict: Verdict }[] = [];
  private config?: FullConfig;

  onBegin(config: FullConfig) {
    this.config = config;
  }

  /** Versión y entorno de la corrida. Se arma al final: el criterio de entrada ya corrió. */
  private environment(): string[] {
    const use = this.config?.projects[0]?.use ?? {};
    return [
      `Versión bajo prueba: ${versionUnderTest()}`,
      `Sistema: ${use.baseURL ?? '?'} · criterio de entrada: ${process.env.SYSTEM_AVAILABLE === '1' ? 'cumplido' : `NO cumplido (${process.env.SYSTEM_UNAVAILABLE_REASON})`}`,
      `Navegador: ${use.channel ?? use.browserName ?? 'chromium'} · zona horaria ${use.timezoneId ?? 'la del sistema'} · idioma ${use.locale ?? '?'}`,
      `Playwright ${this.config?.version ?? '?'} · Node ${process.version} · ${process.platform}`,
    ];
  }

  onTestEnd(test: TestCase, result: TestResult) {
    const inconclusive = test.annotations.some((a) => a.type === 'verdict' && a.description === 'NO CONCLUYENTE');
    const verdict: Verdict = inconclusive ? 'NO CONCLUYENTE'
      : result.status === 'passed' ? 'PASA'
      : result.status === 'skipped' ? 'OMITIDA' : 'NO PASA';
    const id = test.title.split(' ')[0];
    const reqs = test.tags.filter((t) => t.startsWith('@FR-')).map((t) => t.slice(1));
    this.rows.push({ id, title: test.title, reqs, verdict });
  }

  onEnd(result: FullResult) {
    const byReq = new Map<string, { id: string; verdict: Verdict }[]>();
    for (const r of this.rows) for (const req of r.reqs) byReq.set(req, [...(byReq.get(req) ?? []), r]);
    const reqs = [...byReq.keys()].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
    const summary = (list: { verdict: Verdict }[]) => {
      const n = (v: Verdict) => list.filter((x) => x.verdict === v).length;
      return [['PASA', n('PASA')], ['NO PASA', n('NO PASA')], ['NO CONCLUYENTE', n('NO CONCLUYENTE')]]
        .filter(([, c]) => c).map(([v, c]) => `${c} ${v}`).join(', ');
    };

    const lines = [
      '| Requisito | Casos de prueba | Veredictos |',
      '|---|---|---|',
      ...reqs.map((req) => {
        const list = byReq.get(req)!;
        return `| ${req} | ${list.map((x) => `${x.id} (${x.verdict})`).join(', ')} | ${summary(list)} |`;
      }),
    ];
    const total = summary(this.rows);
    const out = path.resolve(process.cwd(), 'system/report/trazabilidad.md');
    mkdirSync(path.dirname(out), { recursive: true });
    const header = [`Corrida: ${new Date().toISOString()} · estado: ${result.status}`, ...this.environment()];
    writeFileSync(out, `# Matriz de trazabilidad\n\n${header.map((h) => `- ${h}`).join('\n')}\n\n${lines.join('\n')}\n\nTotal: ${total}\n`);

    console.log('\nEntorno de la corrida');
    for (const h of header) console.log(`  ${h}`);
    console.log('\nMatriz de trazabilidad (requisito → casos → veredictos)');
    for (const l of lines) console.log(l);
    console.log(`Total: ${total}  ·  guardada en ${path.relative(process.cwd(), out)}`);
  }
}
