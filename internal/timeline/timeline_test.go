package timeline

import "testing"

func TestFirstDivergence(t *testing.T) {
	favicon := Event{Kind: KindRequest, Method: "GET", Path: "/favicon.ico", Anomaly: "HTTP 404", AfterSwitch: true}
	before := Event{Kind: KindRequest, Method: "GET", Path: "/antes", Anomaly: "HTTP 500"}
	chunk := Event{Kind: KindRequest, Method: "GET", Path: "/assets/r-1.js", Anomaly: "HTTP 404", AfterSwitch: true}
	ok := Event{Kind: KindRequest, Method: "GET", Path: "/ok", AfterSwitch: true}

	got := FirstDivergence([]Event{before, ok, favicon, chunk}, [][]Event{{favicon}})
	if got == nil || got.Path != chunk.Path {
		t.Fatalf("divergência = %+v, esperado o chunk", got)
	}
	if got := FirstDivergence([]Event{favicon}, [][]Event{{favicon}}); got != nil {
		t.Fatalf("anomalia presente no controle não é divergência: %+v", got)
	}
}

func TestSwitchSeparatesPhases(t *testing.T) {
	tl := New()
	inFlight := tl.Add(Event{Kind: KindRequest})
	tl.MarkSwitch(Event{Version: "B"})
	tl.Update(inFlight, func(e *Event) { e.Status = 200 })
	tl.Add(Event{Kind: KindRequest})
	ev := tl.Snapshot()
	if ev[0].AfterSwitch || ev[1].AfterSwitch || !ev[2].AfterSwitch || ev[0].Status != 200 {
		t.Fatalf("fases incorretas: %+v", ev)
	}
}
