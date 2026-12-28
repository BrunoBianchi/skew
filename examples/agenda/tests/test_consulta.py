from playwright.sync_api import Page, expect


def test_consulta_comeca_antes_do_deploy_e_termina_depois(page: Page, release):
    page.goto("/")
    page.get_by_label("Paciente").fill("Ana Souza")

    release.switch_to("B")

    page.get_by_role("button", name="Agendar").click()
    expect(page.get_by_role("status")).to_have_text("Consulta agendada")

    # A tela confirmar não basta: a consulta precisa existir uma única vez.
    assert release.read_only_probe("totalDeConsultas") == 1
