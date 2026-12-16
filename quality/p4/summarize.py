"""Resume los resúmenes de k6 (--summary-export) de una o varias corridas.

  python3 -I quality/p4/summarize.py results/qa1-r1.json results/qa1-r2.json ...

Imprime, por corrida y por operación, p95 y tasa de error de la fase medida,
y el veredicto contra los umbrales (P95_MS, error < 1 %).
"""
import json
import os
import re
import sys

P95_MS = float(os.environ.get("P95_MS", "500"))
MAX_ERR = float(os.environ.get("MAX_ERR", "0.01"))


def sub(metrics, name, **tags):
    """Valor del sub-métrico name{scenario:medicion,k:v...} sin importar el orden de las etiquetas."""
    want = {"scenario": "medicion", **tags}
    for key, val in metrics.items():
        m = re.fullmatch(r"([^{]+)\{(.*)\}", key)
        if not m or m.group(1) != name:
            continue
        got = dict(kv.split(":", 1) for kv in m.group(2).split(","))
        if got == want:
            return val
    return None


def main(paths):
    worst = True
    print(f"{'corrida':<22}{'operación':<10}{'p95 (ms)':>10}{'p99 (ms)':>10}{'error':>9}{'429':>6}  veredicto")
    for path in paths:
        data = json.load(open(path))
        metrics = data["metrics"]
        phases = [None]
        if any("phase:durante" in k for k in metrics):
            phases = ["antes", "durante", "despues"]
        for phase in phases:
            extra = {"phase": phase} if phase else {}
            for op in ("crear", "validar", "listar"):
                lat = sub(metrics, "http_req_duration", op=op, **extra)
                err = sub(metrics, "flujo_errores", op=op, **extra)
                if lat is None and err is None:
                    continue
                p95 = lat["p(95)"] if lat else float("nan")
                p99 = lat.get("p(99)", float("nan")) if lat else float("nan")
                rate = err["value"] if err else 0.0
                limit = 0.0 if phase else MAX_ERR
                # Una fase sin latencia registrada (k6 solo exporta los
                # sub-métricos con umbral) se juzga solo por sus errores.
                lat_ok = p95 < P95_MS if lat else True
                ok = lat_ok and (rate == 0 if phase else rate < limit)
                worst &= ok
                label = os.path.basename(path).removesuffix(".json") + (f" [{phase}]" if phase else "")
                print(f"{label:<22}{op:<10}{p95:>10.1f}{p99:>10.1f}{rate:>8.2%}{'':>6}  {'PASA' if ok else 'NO PASA'}")
        total = metrics.get("respuestas_429", {}).get("count", 0)
        flows = metrics.get("iterations", {}).get("count", 0)
        print(f"{'':<22}flujos={flows}  respuestas 429={total}")
    print("\nVeredicto global:", "PASA" if worst else "NO PASA")
    return 0 if worst else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
