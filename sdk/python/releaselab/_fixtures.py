"""Fixtures do pytest-playwright que mudam dentro do ReleaseLab.

Ficam em um módulo à parte porque só valem se forem registradas depois das originais.
"""

from __future__ import annotations

import os
from typing import Any, Dict
from urllib.parse import urlsplit

import pytest


@pytest.fixture(scope="session")
def base_url() -> str:
    return os.environ["RELEASELAB_ORIGIN"]


@pytest.fixture(scope="session")
def browser_type_launch_args(browser_type_launch_args: Dict[str, Any]) -> Dict[str, Any]:
    # Um host fictício em `origin`, como app.test, precisa apontar para o proxy local.
    host = urlsplit(os.environ["RELEASELAB_ORIGIN"]).hostname or ""
    if host in ("localhost", "127.0.0.1") or host.endswith(".localhost"):
        return browser_type_launch_args
    rule = f"--host-resolver-rules=MAP {host} 127.0.0.1"
    return {**browser_type_launch_args, "args": [*browser_type_launch_args.get("args", []), rule]}
