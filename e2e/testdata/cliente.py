"""Usa cada consulta do cliente contra o servidor de verdade e pede a ele uma execução. Escreve o id da release."""

import sys

from releaselab import Client, ReleaseLabError

lab = Client()
candidate = sys.argv[1]

release = lab.releases(verdict="TRANSITION_REGRESSION", limit=1)[0]
assert release["project"] == "loja" and not release["approved"], release
assert lab.release(release["id"])["report"]["scenarios"][0]["divergence"]["event"]["status"] == 400

gate = lab.gate("loja", candidate)
assert (gate["approved"], gate["verdict"]) == (False, "TRANSITION_REGRESSION"), gate
for call, status in [
    (lambda: lab.gate("loja", "nunca-testada"), 404),
    (lambda: lab.start_run("loja"), 404),
    (lambda: lab.start_run("estoque-web", a="--opcao"), 422),
]:
    try:
        call()
    except ReleaseLabError as error:
        assert error.status == status, error
    else:
        raise AssertionError(f"esperava HTTP {status}")

run = lab.wait(lab.start_run("estoque-web")["id"], timeout=90, interval=0.2)
assert run["status"] == "done", run
assert "TRANSITION_REGRESSION" in lab.run_log(run["id"])
assert lab.runs(project="estoque-web", limit=1)[0]["id"] == run["id"]
print(run["releaseId"])
