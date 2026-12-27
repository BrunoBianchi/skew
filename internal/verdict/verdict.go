// Package verdict classifica o resultado das transições.
package verdict

// Status é o resultado de uma execução, célula ou cenário.
type Status string

const (
	Pass                 Status = "PASS"
	Fail                 Status = "FAIL"
	TransitionRegression Status = "TRANSITION_REGRESSION"
	Inconclusive         Status = "INCONCLUSIVE"
	Flaky                Status = "FLAKY"
)

const (
	ControlA   = "A-A"
	ControlB   = "B-B"
	Transition = "A-B"
)

// Transitions lista as transições suportadas, na ordem em que são executadas.
var Transitions = []string{ControlA, ControlB, Transition}

// Cell resume as repetições de uma mesma transição.
func Cell(runs []Status) Status {
	var pass, fail int
	for _, s := range runs {
		switch s {
		case Pass:
			pass++
		case Fail:
			fail++
		}
	}
	switch {
	case pass > 0 && fail > 0:
		return Flaky
	case len(runs) == 0 || pass+fail < len(runs):
		return Inconclusive
	case fail > 0:
		return Fail
	default:
		return Pass
	}
}

// Scenario decide o veredito a partir das células e explica o motivo.
func Scenario(cells map[string]Status) (Status, string) {
	if cells[ControlB] == Fail {
		return Fail, "A versão B falha mesmo sem troca de versão: é uma regressão comum, não de transição."
	}
	for _, t := range Transitions {
		if cells[t] == Flaky {
			return Flaky, "As repetições de " + t + " divergiram."
		}
	}
	for _, t := range Transitions {
		if cells[t] == Inconclusive {
			return Inconclusive, "A execução " + t + " não testou o que deveria."
		}
	}
	if cells[ControlA] == Fail {
		return Inconclusive, "A versão A falha mesmo sem troca de versão: não há linha de base para comparar."
	}
	if cells[Transition] == Fail {
		if cells[ControlA] == Pass && cells[ControlB] == Pass {
			return TransitionRegression, "As duas versões passam isoladas, mas a jornada quebra quando a versão muda no meio."
		}
		return Fail, "A jornada falha durante a troca. Sem os controles A-A e B-B não dá para atribuir a falha à transição."
	}
	if len(cells) == 0 {
		return Inconclusive, "Nenhuma transição foi executada."
	}
	return Pass, "A jornada termina como esperado em todas as transições executadas."
}

// Overall devolve o pior status de um conjunto.
func Overall(all []Status) Status {
	order := []Status{TransitionRegression, Fail, Flaky, Inconclusive, Pass}
	for _, want := range order {
		for _, s := range all {
			if s == want {
				return want
			}
		}
	}
	return Inconclusive
}

// ExitCode traduz os vereditos em código de saída, ignorando os permitidos pela política.
func ExitCode(all []Status, allow []string) int {
	allowed := map[Status]bool{Pass: true}
	for _, a := range allow {
		allowed[Status(a)] = true
	}
	code := 0
	for _, s := range all {
		if allowed[s] {
			continue
		}
		if s != Inconclusive {
			return 1
		}
		code = 3
	}
	if len(all) == 0 {
		return 3
	}
	return code
}
