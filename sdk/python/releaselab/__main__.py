"""O comando ``releaselab``, também como ``python -m releaselab``."""

from __future__ import annotations

import os
import sys

from releaselab._binary import find
from releaselab._errors import ReleaseLabError


def main() -> None:
    try:
        program = find()
        os.execv(program, [program, *sys.argv[1:]])
    except (ReleaseLabError, OSError) as error:
        print(f"erro: {error}", file=sys.stderr)
        sys.exit(2)


if __name__ == "__main__":
    main()
