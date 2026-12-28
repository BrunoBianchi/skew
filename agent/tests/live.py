"""Avalia o agente com um modelo de verdade: a causa está certa? O motor aprova a correção?

    RELEASELAB_BIN=../bin/releaselab python tests/live.py              # todos os casos, com o proxy de teste
    python tests/live.py estoque agenda --runs 3 --out /tmp/avaliacao
    python tests/live.py --api                                         # com a sua chave e o modelo configurado

Precisa do ReleaseLab, de `npm ci` em examples/ e do Chromium do Playwright. Não roda no CI.
"""

from __future__ import annotations

import argparse
import contextlib
import json
import os
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any

from cases import CASES
from claude_proxy import Proxy
from releaselab_agent import Settings, chat_model, diagnose

BINARY = os.environ.get("RELEASELAB_BIN", "releaselab")


def evaluate(name: str, run: int, folder: Path) -> dict[str, Any]:
    case = CASES[name]
    config = case.write(folder / f"{name}-{run}" / "projeto")
    engine = subprocess.run([BINARY, "run", "-c", str(config)], capture_output=True, text=True, check=False)
    row: dict[str, Any] = {"case": name, "run": run, "ok": False}
    if engine.returncode not in (1, 2):  # reprovado ou inconclusivo
        return row | {"note": f"o motor saiu com {engine.returncode}: {(engine.stdout + engine.stderr)[-1500:]}"}
    start = time.monotonic()
    settings = Settings(model=chat_model(), embeddings=None, binary=BINARY)
    try:
        result = diagnose(str(config), approve=(lambda patch: True) if case.fixable else None, settings=settings)
    except Exception as error:
        return row | {"note": f"{type(error).__name__}: {error}"}
    (folder / f"{name}-{run}.md").write_text(result.markdown, "utf-8")
    (folder / f"{name}-{run}.json").write_text(json.dumps(result.as_dict(), ensure_ascii=False, indent=2), "utf-8")
    d = result.diagnosis
    verdict = (result.state.get("verification") or {}).get("verdict", "")
    right = bool(d and d.pattern in case.patterns and d.confidence != "baixa")
    return row | {
        "ok": right and (verdict == "PASS" if case.fixable else not result.patch),
        "pattern": d.pattern if d else "",
        "confidence": d.confidence if d else "",
        "citations": len(d.citations) if d else 0,
        "engine": verdict or "-",
        "trials": result.state.get("trials", 0),
        "calls": result.usage["calls"],
        "seconds": round(time.monotonic() - start),
        "note": result.state.get("failure") or (result.state.get("note", "") if not result.patch else ""),
    }


def main() -> int:
    parser = argparse.ArgumentParser(description="Avalia o agente com um modelo de verdade.")
    parser.add_argument("cases", nargs="*", choices=[*CASES, []], help=", ".join(CASES))
    parser.add_argument("--runs", type=int, default=1)
    parser.add_argument("--jobs", type=int, default=3)
    parser.add_argument("--out", default="")
    parser.add_argument("--api", action="store_true", help="usa a chave da API em vez do proxy de teste")
    args = parser.parse_args()
    folder = Path(args.out or tempfile.mkdtemp(prefix="avaliacao-")).resolve()
    folder.mkdir(parents=True, exist_ok=True)
    proxy = None if args.api else Proxy()
    if proxy:
        os.environ |= {"ANTHROPIC_BASE_URL": proxy.url, "ANTHROPIC_API_KEY": proxy.key}
    with proxy or contextlib.nullcontext(), ThreadPoolExecutor(args.jobs) as pool:
        jobs = [pool.submit(evaluate, n, r, folder) for r in range(1, args.runs + 1) for n in args.cases or CASES]
        rows = [job.result() for job in jobs]
    for row in rows:
        print(json.dumps(row, ensure_ascii=False))
    right = sum(row["ok"] for row in rows)
    print(f"{right}/{len(rows)} certos" + (f", {proxy.calls} chamadas, US$ {proxy.cost:.2f}" if proxy else ""))
    print(f"textos em {folder}", file=sys.stderr)
    return 0 if right == len(rows) else 1


if __name__ == "__main__":
    raise SystemExit(main())
