"""Localiza o programa em Go que faz o trabalho."""

from __future__ import annotations

import os
import platform
from pathlib import Path

from releaselab._errors import ReleaseLabError

_ARCHITECTURES = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}


def find() -> str:
    """Procura em RELEASELAB_BIN, no próprio pacote e no PATH, nesta ordem."""
    chosen = os.environ.get("RELEASELAB_BIN")
    if chosen:
        return chosen
    system = platform.system().lower()
    machine = platform.machine().lower()
    bundled = Path(__file__).parent / "native" / f"releaselab_{system}_{_ARCHITECTURES.get(machine, machine)}"
    if bundled.is_file():
        if not os.access(bundled, os.X_OK):
            bundled.chmod(0o755)
        return str(bundled)
    for folder in os.get_exec_path():
        candidate = Path(folder, "releaselab")
        if candidate.is_file() and os.access(candidate, os.X_OK) and not _is_script(candidate):
            return str(candidate)
    raise ReleaseLabError(
        f"não há um programa releaselab para {system}/{machine}. Instale o pacote de uma release, em "
        "https://github.com/BrunoBianchi/skew/releases, ou aponte RELEASELAB_BIN para o programa."
    )


def _is_script(path: Path) -> bool:
    # Os comandos que o pip e o npm instalam são scripts que voltariam para cá.
    with path.open("rb") as file:
        return file.read(2) == b"#!"
