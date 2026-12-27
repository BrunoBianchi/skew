package verdict

import "testing"

func TestCell(t *testing.T) {
	for name, c := range map[string]struct {
		in   []Status
		want Status
	}{
		"todas passam":              {[]Status{Pass, Pass}, Pass},
		"todas falham":              {[]Status{Fail, Fail}, Fail},
		"divergem":                  {[]Status{Pass, Fail}, Flaky},
		"uma inconclusiva":          {[]Status{Pass, Inconclusive}, Inconclusive},
		"falha mais inconclusiva":   {[]Status{Fail, Inconclusive}, Inconclusive},
		"nada executado não aprova": {nil, Inconclusive},
	} {
		if got := Cell(c.in); got != c.want {
			t.Errorf("%s: %s, esperado %s", name, got, c.want)
		}
	}
}

func TestScenario(t *testing.T) {
	type cells = map[string]Status
	for name, c := range map[string]struct {
		in   cells
		want Status
	}{
		"tudo passa":                      {cells{ControlA: Pass, ControlB: Pass, Transition: Pass}, Pass},
		"só a transição falha":            {cells{ControlA: Pass, ControlB: Pass, Transition: Fail}, TransitionRegression},
		"B quebrada não é transição":      {cells{ControlA: Pass, ControlB: Fail, Transition: Fail}, Fail},
		"sem linha de base":               {cells{ControlA: Fail, ControlB: Pass, Transition: Fail}, Inconclusive},
		"A quebrada e transição aprovada": {cells{ControlA: Fail, ControlB: Pass, Transition: Pass}, Inconclusive},
		"sem controles não atribui":       {cells{Transition: Fail}, Fail},
		"com um controle só não atribui":  {cells{ControlA: Pass, Transition: Fail}, Fail},
		"instável":                        {cells{ControlA: Pass, ControlB: Pass, Transition: Flaky}, Flaky},
		"controle inconclusivo contamina": {cells{ControlA: Inconclusive, ControlB: Pass, Transition: Fail}, Inconclusive},
		"B quebrada vence A inconclusiva": {cells{ControlA: Inconclusive, ControlB: Fail, Transition: Pass}, Fail},
		"nenhuma transição não é sucesso": {cells{}, Inconclusive},
	} {
		if got, reason := Scenario(c.in); got != c.want || reason == "" {
			t.Errorf("%s: %s (%q), esperado %s", name, got, reason, c.want)
		}
	}
}

func TestDecide(t *testing.T) {
	must := func(all ...Status) (out []Result) {
		for _, s := range all {
			out = append(out, Result{s, true})
		}
		return out
	}
	optional := func(s Status) Result { return Result{s, false} }
	for _, c := range []struct {
		in    []Result
		allow []string
		want  int
	}{
		{must(Pass), nil, ExitPass},
		{nil, nil, ExitInconclusive},
		{must(Pass, Inconclusive), nil, ExitInconclusive},
		{must(Inconclusive, Pass), nil, ExitInconclusive},
		{must(Inconclusive, TransitionRegression), nil, ExitFail},
		{must(Flaky), nil, ExitFail},
		{must(Flaky, Inconclusive), []string{"FLAKY", "INCONCLUSIVE"}, ExitPass},
		{must(Inconclusive, Fail), []string{"INCONCLUSIVE"}, ExitFail},
		{append(must(Pass), optional(TransitionRegression)), nil, ExitPass},
		{append(must(Fail), optional(Pass)), nil, ExitFail},
		{[]Result{optional(Pass)}, nil, ExitInconclusive},
	} {
		if got := Decide(c.in, c.allow); got != c.want {
			t.Errorf("Decide(%v, %v) = %d, esperado %d", c.in, c.allow, got, c.want)
		}
	}
}
