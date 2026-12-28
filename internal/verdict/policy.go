package verdict

// Códigos de saída do comando. Só ExitPass libera a entrega.
const (
	ExitPass         = 0
	ExitFail         = 1
	ExitInconclusive = 2 // também configuração, download ou build que falhou
	ExitInternal     = 3 // falha do próprio ReleaseLab
)

// Result é o veredito de um cenário e se ele pode reprovar a entrega.
type Result struct {
	Status   Status
	Critical bool
}

// Decide aplica a política e devolve o código de saída. allow lista os vereditos tolerados.
func Decide(results []Result, allow []string) int {
	allowed := map[Status]bool{Pass: true}
	for _, a := range allow {
		allowed[Status(a)] = true
	}
	code, tested := ExitPass, false
	for _, r := range results {
		if !r.Critical {
			continue
		}
		tested = true
		switch {
		case allowed[r.Status]:
		case r.Status == Inconclusive:
			code = ExitInconclusive
		default:
			return ExitFail
		}
	}
	if !tested {
		return ExitInconclusive
	}
	return code
}
