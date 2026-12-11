/**
 * Reporte de trazabilidad: requisito → casos de prueba → veredictos.
 * Cada prueba declara sus requisitos con etiquetas (`tag: ['@FR-5.1']`) y su
 * ID al inicio del título. Veredictos: PASA, NO PASA o NO CONCLUYENTE (sistema no
 * disponible). Se imprime al final y se guarda en system/report/trazabilidad.md.
 */
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { FullResult, Reporter, TestCase, TestResult } from '@playwright/test/reporter';

type Verdict = 'PASA' | 'NO PASA' | 'NO CONCLUYENTE' | 'OMITIDA';

export default class TraceabilityReporter implements Reporter {
  private rows: { id: string; title: string; reqs: string[]; verdict: Verdict }[] = [];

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
    writeFileSync(out, `# Matriz de trazabilidad\n\nCorrida: ${new Date().toISOString()} · estado: ${result.status}\n\n${lines.join('\n')}\n\nTotal: ${total}\n`);

    console.log('\nMatriz de trazabilidad (requisito → casos → veredictos)');
    for (const l of lines) console.log(l);
    console.log(`Total: ${total}  ·  guardada en ${path.relative(process.cwd(), out)}`);
  }
}
