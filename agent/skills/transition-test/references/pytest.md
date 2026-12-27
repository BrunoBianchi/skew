# O teste em Python

```python
from playwright.sync_api import Page, expect


def test_consulta_comeca_antes_do_deploy_e_termina_depois(page: Page, release):
    page.goto("/")
    page.get_by_label("Paciente").fill("Ana Souza")

    release.switch_to("B")  # o deploy acontece aqui, com a página aberta

    page.get_by_role("button", name="Agendar").click()
    expect(page.get_by_role("status")).to_have_text("Consulta agendada")
    assert release.read_only_probe("totalDeConsultas") == 1
```

Precisa do `pytest-playwright` e do Chromium: `pip install pytest-playwright && playwright install chromium`. Vale a
API síncrona. A fixture `release` chega sozinha em `releaselab run`:

| Membro | O que faz |
|---|---|
| `release.switch_to("B")` | troca o servidor; nas transições A-A e B-B só marca o ponto |
| `release.read_only_probe(nome)` | executa uma probe do `releaselab.yml` na versão ativa |
| `release.active` | `False` fora do ReleaseLab |

## Na suíte normal

Com o pacote `releaselab` instalado, a mesma fixture existe em `pytest`, e `switch_to` não faz nada. Uma probe só
existe no ReleaseLab: proteja-a com `if release.active:`. O pacote também traz o tipo, `from releaselab import
Release`.

## Cuidados

- Abra a aplicação com caminhos relativos: `page.goto("/")`. O endereço vem do ReleaseLab.
- Não recarregue depois da troca, a não ser que a recarga seja o que está em teste.
- Espere por estado (`expect(...).to_have_text`), nunca com `sleep` ou `wait_for_timeout`.
- Entre na aplicação dentro do teste, antes da troca. Uma sessão pronta esconde problemas de sessão.
- Para detectar exceções que não mudam a tela: `page.on("pageerror", erros.append)` e `assert erros == []` no fim.
- O interpretador é o do `.venv` do projeto. Para usar outro, defina `playwright.python`.
- Um cenário executa um teste. Se o arquivo tem vários que usam `release`, escolha com `grep`, que vira o `-k` do
  pytest.
