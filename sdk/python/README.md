# releaselab para Python

Testa se quem está usando a aplicação sobrevive ao próximo deploy: abre a versão A em um navegador real, troca o
servidor para a versão B no meio da jornada e confere se ela termina.

```sh
pip install "https://github.com/BrunoBianchi/skew/releases/download/v1.0.0/releaselab-1.0.0-py3-none-any.whl"
pip install pytest-playwright && playwright install chromium
releaselab init
releaselab run
```

O pacote traz o comando pronto para Linux e macOS, a fixture do pytest e o cliente do servidor. Não tem dependências.

## O teste

```python
from playwright.sync_api import Page, expect
from releaselab import Release


def test_compra(page: Page, release: Release) -> None:
    page.goto("/")
    page.get_by_role("button", name="Adicionar").click()
    release.switch_to("B")  # o deploy acontece aqui, com a página aberta
    page.get_by_role("button", name="Finalizar").click()
    expect(page.get_by_text("Pedido confirmado")).to_be_visible()
```

Na suíte normal, com `pytest`, `switch_to` não faz nada e o teste continua valendo.

## A partir de um script

```python
import releaselab

report = releaselab.run("releaselab.yml", a="deployed:production", b="main")
if not report["approved"]:
    raise SystemExit(report["verdict"])
```

`run` devolve o relatório mesmo quando a versão é reprovada. `ReleaseLabError` quer dizer que não foi possível testar.

## Com o servidor

```python
from releaselab import Client

lab = Client()  # RELEASELAB_SERVER_URL e RELEASELAB_SERVER_TOKEN
gate = lab.gate("loja", "sha256:…")
print(gate["approved"], gate["reason"])
```

A documentação completa está em <https://github.com/BrunoBianchi/skew>.
