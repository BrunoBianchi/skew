from __future__ import annotations

import json
import os
import subprocess
import sys
from collections import deque
from threading import Thread
from typing import IO, TYPE_CHECKING, Deque, Mapping, Optional, Union, cast

from releaselab._binary import find
from releaselab._errors import ReleaseLabError

if TYPE_CHECKING:
    from releaselab.types import Report


def run(
    config: Union[str, "os.PathLike[str]"] = "releaselab.yml",
    *,
    a: Optional[str] = None,
    b: Optional[str] = None,
    image_a: Optional[str] = None,
    image_b: Optional[str] = None,
    profile: Optional[str] = None,
    scenario: Optional[str] = None,
    transition: Optional[str] = None,
    repeat: Optional[int] = None,
    out: Union[str, "os.PathLike[str]", None] = None,
    cwd: Union[str, "os.PathLike[str]", None] = None,
    env: Optional[Mapping[str, str]] = None,
) -> "Report":
    """Executa ``releaselab run`` e devolve o relatório, aprovado ou não.

    Só ``report["approved"]`` libera a entrega. ``ReleaseLabError`` indica que não foi possível testar.
    O progresso sai em ``sys.stderr``. ``env`` acrescenta variáveis às do processo atual.
    """
    options = {
        "-c": config, "--a": a, "--b": b, "--image-a": image_a, "--image-b": image_b, "--profile": profile,
        "--scenario": scenario, "--transition": transition, "--repeat": repeat, "--out": out,
    }  # fmt: skip
    command = [find(), "run", "--json"]
    for flag, value in options.items():
        if value is not None:
            command += [flag, os.fspath(value) if isinstance(value, os.PathLike) else str(value)]
    process = subprocess.Popen(
        command, cwd=cwd, env={**os.environ, **(env or {})}, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
        encoding="utf-8", errors="replace",
    )  # fmt: skip
    tail: Deque[str] = deque(maxlen=20)
    relay = Thread(target=_relay, args=(process.stderr, tail), daemon=True)
    relay.start()
    try:
        output = cast(IO[str], process.stdout).read()
        process.wait()
    except BaseException:
        # Interromper aqui interrompe o teste, que ainda derruba os servidores que subiu.
        process.terminate()
        process.wait()
        raise
    relay.join()
    if not output:
        raise ReleaseLabError(_reason(tail) or f"o releaselab terminou com o código {process.returncode}")
    return cast("Report", json.loads(output))


def _relay(source: IO[str], tail: Deque[str]) -> None:
    for line in source:
        sys.stderr.write(line)
        tail.append(line)


def _reason(tail: Deque[str]) -> str:
    text = "".join(tail).strip()
    return text[text.rfind("erro: ") + len("erro: ") :] if "erro: " in text else text
