package doku

import (
	"testing"
	"time"
)

func TestScenario_FailsThenRecovers(t *testing.T) {
	h := newHarness(t)
	r := h.send("POST", "/__mock/scenarios",
		`{"operation":"generate","httpStatus":500,"caseCode":"01","responseMessage":"Internal Server Error","times":2}`, nil)
	if r.status != 201 {
		t.Fatalf("add scenario: %d %v", r.status, r.body)
	}
	// The same X-EXTERNAL-ID is reused on purpose: a failed call must not use it up.
	hd := h.headers(pathGenerate, generateBody)
	for i := 0; i < 2; i++ {
		h.send("POST", pathGenerate, generateBody, hd).want(t, "5004701", "Internal Server Error")
	}
	h.send("POST", pathGenerate, generateBody, hd).want(t, "2004700", msgSuccess)
}

func TestScenario_DelayStillProcesses(t *testing.T) {
	h := newHarness(t)
	h.send("POST", "/__mock/scenarios", `{"operation":"generate","delayMs":30}`, nil)
	start := time.Now()
	h.create()
	if time.Since(start) < 30*time.Millisecond {
		t.Error("delay was not applied")
	}
}

// A client that times out and retries must see that DOKU already has the request.
func TestScenario_DelayedCallIsProcessedBeforeTheWait(t *testing.T) {
	h := newHarness(t)
	h.send("POST", "/__mock/scenarios", `{"operation":"generate","delayMs":300}`, nil)
	hd := h.headers(pathGenerate, generateBody)
	first := make(chan reply, 1)
	go func() { first <- h.send("POST", pathGenerate, generateBody, hd) }()
	for h.send("GET", "/__mock/qris/TX-1", "", nil).status != 200 {
		time.Sleep(time.Millisecond)
	}
	h.send("POST", pathGenerate, generateBody, hd).want(t, "4094700", "Conflict")
	select {
	case <-first:
		t.Fatal("the delayed call answered before the retry")
	default:
	}
	(<-first).want(t, "2004700", msgSuccess)
}

func TestScenario_Clear(t *testing.T) {
	h := newHarness(t)
	h.send("POST", "/__mock/scenarios", `{"operation":"generate","httpStatus":500,"caseCode":"01"}`, nil)
	h.send("DELETE", "/__mock/scenarios", "", nil)
	h.create()
}

func TestScenario_RejectsBadInput(t *testing.T) {
	h := newHarness(t)
	for _, body := range []string{
		`{`, `{}`, `{"operation":"generate"}`, `{"operation":"pay","delayMs":10}`,
		`{"operation":"generate","httpStatus":200,"caseCode":"00"}`,
		`{"operation":"generate","httpStatus":500,"caseCode":"1"}`,
		`{"operation":"generate","delayMs":60001}`,
	} {
		if r := h.send("POST", "/__mock/scenarios", body, nil); r.status != 400 {
			t.Errorf("%s: %d, want 400", body, r.status)
		}
	}
}
