from __future__ import annotations

from typing import Optional


class ReleaseLabError(Exception):
    """Não foi possível testar ou falar com o servidor. Uma jornada que quebra não é um erro: está no relatório."""

    def __init__(self, message: str, status: Optional[int] = None) -> None:
        super().__init__(message)
        #: Código HTTP, quando o erro veio do servidor.
        self.status = status
