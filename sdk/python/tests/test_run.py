from __future__ import annotations

import os
import signal
import subprocess
import sys
import time

import pytest

import releaselab
from releaselab._binary import find


@pytest.fixture
def program(tmp_path, monkeypatch):
    """Troca o releaselab por um script."""

    def create(body):
        path = tmp_path / "programa"
        path.write_text(f"#!/bin/sh\n{body}\n")
        path.chmod(0o755)
        monkeypatch.setenv("RELEASELAB_BIN", str(path))
        return path

    return create


def test_report_is_returned_even_when_rejected(program, tmp_path, capsys):
    program(f'echo "$@" > {tmp_path}/args; echo progresso >&2; echo \'{{"approved": false}}\'; exit 1')
    report = releaselab.run(tmp_path / "x.yml", a="v1", profile="quick", repeat=2)
    assert report == {"approved": False}
    assert (tmp_path / "args").read_text().strip() == f"run --json -c {tmp_path}/x.yml --a v1 --profile quick --repeat 2"
    assert capsys.readouterr().err == "progresso\n"


def test_failure_to_test_raises(program):
    program("echo versão A >&2; echo 'erro: a versão A não existe' >&2; echo detalhe >&2; exit 2")
    with pytest.raises(releaselab.ReleaseLabError, match="^a versão A não existe\ndetalhe$"):
        releaselab.run()
    program("exit 3")
    with pytest.raises(releaselab.ReleaseLabError, match="código 3"):
        releaselab.run()


def test_interrupting_stops_the_program(program, tmp_path):
    program(f"trap 'touch {tmp_path}/limpo; exit 1' TERM; touch {tmp_path}/subiu; while :; do sleep 0.05; done")
    code = "import releaselab, signal; signal.signal(signal.SIGINT, signal.default_int_handler); releaselab.run()"
    # Em um grupo próprio, para o sinal chegar só ao Python.
    process = subprocess.Popen([sys.executable, "-c", code], stderr=subprocess.DEVNULL, start_new_session=True)
    deadline = time.monotonic() + 10
    while not (tmp_path / "subiu").exists() and time.monotonic() < deadline:
        time.sleep(0.01)
    process.send_signal(signal.SIGINT)
    assert process.wait(10) != 0
    assert (tmp_path / "limpo").exists()


def test_command_never_finds_itself(tmp_path, monkeypatch):
    monkeypatch.delenv("RELEASELAB_BIN", raising=False)
    for name, content in {"script": b"#!/usr/bin/python3\n", "programa": b"\x7fELF"}.items():
        (tmp_path / name).mkdir()
        (tmp_path / name / "releaselab").write_bytes(content)
        (tmp_path / name / "releaselab").chmod(0o755)
    monkeypatch.setenv("PATH", f"{tmp_path}/script{os.pathsep}{tmp_path}/programa")
    assert find() == f"{tmp_path}/programa/releaselab"
    monkeypatch.setenv("PATH", f"{tmp_path}/script")
    with pytest.raises(releaselab.ReleaseLabError, match="releases"):
        find()


def test_package_does_not_need_pytest():
    code = "import sys, releaselab, releaselab.types; sys.exit('pytest' in sys.modules)"
    assert subprocess.run([sys.executable, "-c", code]).returncode == 0
