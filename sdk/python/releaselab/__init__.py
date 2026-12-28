"""Testa se quem está usando a aplicação sobrevive ao próximo deploy."""

from releaselab._errors import ReleaseLabError
from releaselab._release import Release
from releaselab._run import run
from releaselab._version import __version__
from releaselab.client import Client

__all__ = ["Client", "Release", "ReleaseLabError", "__version__", "run"]
