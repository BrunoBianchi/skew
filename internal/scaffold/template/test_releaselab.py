from playwright.sync_api import Page, expect


def test_quem_esta_com_a_pagina_aberta_continua_depois_do_deploy(page: Page, release):
    erros = []
    page.on("pageerror", erros.append)

    # Antes do deploy: a pessoa abre a aplicação e começa algo.
    page.goto("/")

    release.switch_to("B")

    # Depois do deploy, na mesma aba e sem recarregar: ela continua de onde estava.
    # Seguir o primeiro link é só um exemplo. Troque pela sua jornada: preencher, salvar e conferir o resultado.
    link = page.locator('a[href^="/"]:visible').first
    if link.count():
        link.click()

    expect(page.locator("body")).not_to_be_empty()
    assert erros == []
