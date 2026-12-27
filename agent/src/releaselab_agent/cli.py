"""O comando releaselab-agent."""

from __future__ import annotations

import argparse
import json
import os
import sys
from pathlib import Path

from . import AgentError, NothingFailed, Result, Settings, __version__, chat_model, diagnose

_STEPS = {
    "retrieve": "procurando os trechos de código que falam da falha",
    "investigate": "investigando a causa",
    "review": "conferindo as citações",
    "propose": "escrevendo a correção",
    "trial": "rodando o motor com a correção em uma cópia do projeto",
}


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="releaselab-agent",
        description="Explica por que um teste de transição do ReleaseLab falhou e propõe a correção.",
        epilog="Códigos de saída: 0 há um diagnóstico, 1 o modelo não chegou a uma conclusão, 2 erro de uso, de "
        "ambiente ou do provedor. Nenhum deles diz se a versão pode ser publicada: isso é o releaselab run.",
    )
    parser.add_argument("--version", action="version", version=__version__)
    commands = parser.add_subparsers(dest="command", required=True)
    d = commands.add_parser("diagnose", help="explica uma falha do último relatório")
    d.add_argument("-c", "--config", default="releaselab.yml", help="arquivo de configuração")
    d.add_argument(
        "--report", default="", help="pasta do relatório (padrão: .releaselab/report ao lado da configuração)"
    )
    d.add_argument("--scenario", default="", help="cenário a explicar (padrão: o primeiro que não passou)")
    d.add_argument("--code-a", default="", help="commit da versão A, quando ela é uma imagem ou um endereço")
    d.add_argument("--code-b", default="", help="commit da versão B, quando ela é uma imagem ou um endereço")
    d.add_argument("--no-fix", action="store_true", help="só explica, sem propor correção")
    d.add_argument(
        "--verify", action="store_true", help="testa a correção em uma cópia do projeto, depois de perguntar"
    )
    d.add_argument("--yes", action="store_true", help="com --verify, testa sem perguntar")
    d.add_argument("--out", default="", help="pasta dos arquivos (padrão: .releaselab/diagnostico)")
    d.add_argument("--format", choices=("markdown", "json"), default="markdown", help="o que mostrar na saída")
    d.add_argument(
        "--model", default="", help="provedor:modelo (padrão: RELEASELAB_AGENT_MODEL ou o Claude mais recente)"
    )
    d.add_argument("--effort", default="", help="esforço de raciocínio, como low, medium ou high")
    return parser


def _say(text: str) -> None:
    print(f"releaselab-agent: {text}", file=sys.stderr, flush=True)


def _confirm(patch: str) -> bool:
    print(patch, file=sys.stderr)
    if not sys.stdin.isatty():
        _say("sem um terminal para perguntar, a correção não foi testada; use --yes para testar assim mesmo")
        return False
    print("Rodar o teste com esta correção em uma cópia do projeto? [s/N] ", end="", file=sys.stderr, flush=True)
    return sys.stdin.readline().strip().lower() in ("s", "sim", "y", "yes")


def _save(result: Result, out: str) -> Path:
    folder = Path(out) if out else result.case.config.parent / ".releaselab" / "diagnostico"
    folder.mkdir(parents=True, exist_ok=True)
    ignore = folder.parent / ".gitignore"
    if not out and not ignore.exists():
        ignore.write_text("*\n", "utf-8")
    (folder / "summary.md").write_text(result.markdown, "utf-8")
    (folder / "diagnostico.json").write_text(json.dumps(result.as_dict(), ensure_ascii=False, indent=2), "utf-8")
    patch = folder / "correcao.patch"
    if result.patch:
        patch.write_text(result.patch, "utf-8")
    else:
        patch.unlink(missing_ok=True)
    return folder


def main(argv: list[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    try:
        result = diagnose(
            args.config,
            report=args.report,
            scenario=args.scenario,
            code_a=args.code_a,
            code_b=args.code_b,
            propose=not args.no_fix,
            approve=((lambda patch: True) if args.yes else _confirm) if args.verify else None,
            settings=Settings(
                model=chat_model(args.model, args.effort), binary=os.environ.get("RELEASELAB_BIN") or "releaselab"
            ),
            progress=lambda step: _say(_STEPS[step]) if step in _STEPS else None,
        )
    except NothingFailed as nothing:
        _say(str(nothing))
        return 0
    except AgentError as error:
        _say(str(error))
        return 2
    except KeyboardInterrupt:
        return 130
    except Exception as error:  # cada provedor tem os seus erros; todos param aqui
        _say(f"{type(error).__name__}: {error}")
        return 2
    folder = _save(result, args.out)
    print(result.markdown if args.format == "markdown" else json.dumps(result.as_dict(), ensure_ascii=False, indent=2))
    used = result.usage
    calls = "1 chamada" if used["calls"] == 1 else f"{used['calls']} chamadas"
    _say(f"{calls} ao modelo, {used['input_tokens']} tokens lidos e {used['output_tokens']} escritos")
    if result.patch:
        patch = os.path.relpath(folder / "correcao.patch", result.case.root)
        _say(f"para aplicar, na raiz do repositório: git apply {patch}")
    return 0 if result.diagnosis else 1
