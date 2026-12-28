from __future__ import annotations

import re

import pytest
from markdown_it import MarkdownIt

from conftest import Project, answer, proposal, settings
from releaselab_agent import diagnose
from releaselab_agent.render import fence, plain


@pytest.mark.parametrize(
    "text",
    [
        "![x](http://mal/p.png)",
        "[clique](https://mal)",
        "<https://mal>",
        "<img src=x onerror=1>",
        "<a href='https://mal'>x</a>",
        "\\<img src=x>",  # a barra que já existe não anula a nossa
        "\\[x](https://mal)",
        "**grite** e __grite__ e _isto_ e ~~aquilo~~",
        "# título\n  ## outro",
        "`código`",
        "fecha <!-- releaselab:x -->",
        "[x]: https://mal\n\n[x]",
    ],
)
def test_text_from_the_model_has_no_power(text: str) -> None:
    html = MarkdownIt().render("Antes. " + plain(text) + "\n\n" + plain(text))
    assert set(re.findall(r"<(\w+)", html)) == {"p"}, html


@pytest.mark.parametrize("text", ["@alguem", "#123", "www.mal.com", "https://mal.com"])
def test_github_does_not_link_it(text: str) -> None:
    assert text not in plain(f"veja {text} agora")


def test_code_names_stay_readable() -> None:
    assert plain("SECRET_KEY em a || b, item #x") == "SECRET_KEY em a || b, item #x"


def test_code_cannot_close_the_block() -> None:
    assert fence("a\n```\n@todos").startswith("````\n")


def test_says_who_wrote_it_and_who_decides(project: Project) -> None:
    text = diagnose(project.config, settings=settings(answer(summary="Oi @time\n# título"), proposal())).markdown
    assert "Escrito por um modelo de IA" in text and "que é do motor" in text
    assert "@time" not in text and "\n# título" not in text
    assert "ainda não testada" in text and "`server.js`, linha 7:" in text


def test_a_fix_in_the_configuration_needs_the_real_deploy(project: Project) -> None:
    edit = {"path": "releaselab.yml", "old": "MODO: teste", "new": "MODO: teste, SECRET_KEY: fixa"}
    text = diagnose(project.config, settings=settings(answer(), proposal(edit))).markdown
    assert "só vale se o deploy de verdade passar a fazer o mesmo" in text
