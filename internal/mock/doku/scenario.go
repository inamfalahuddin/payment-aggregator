package doku

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

const maxDelay = time.Minute

// scenario makes the next calls to one operation slow, or fail on purpose.
type scenario struct {
	Operation       string `json:"operation"` // generate, query, refund or expire
	HTTPStatus      int    `json:"httpStatus"`
	CaseCode        string `json:"caseCode"`
	ResponseMessage string `json:"responseMessage"`
	DelayMS         int    `json:"delayMs"`
	Times           int    `json:"times"` // how many calls it applies to; default 1
}

var operationPaths = map[string]string{
	"generate": pathGenerate,
	"query":    pathQuery,
	"refund":   pathRefund,
	"expire":   pathExpire,
}

func (s *Server) addScenario(w http.ResponseWriter, r *http.Request) {
	var sc scenario
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&sc)
	path := operationPaths[sc.Operation]
	badError := sc.HTTPStatus != 0 && (sc.HTTPStatus < 400 || sc.HTTPStatus > 599 || len(sc.CaseCode) != 2)
	badDelay := sc.DelayMS < 0 || time.Duration(sc.DelayMS)*time.Millisecond > maxDelay
	if err != nil || path == "" || badError || badDelay || sc.Times < 0 || (sc.HTTPStatus == 0 && sc.DelayMS == 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "need operation (generate|query|refund|expire), and httpStatus 400-599 with a 2-digit caseCode, or delayMs 1-60000",
		})
		return
	}
	if sc.Times == 0 {
		sc.Times = 1
	}
	s.mu.Lock()
	s.scenarios[path] = &sc
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, sc)
}

func (s *Server) clearScenarios(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	clear(s.scenarios)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"status": "cleared"})
}

// runScenario applies the scenario set for path. With an error it answers the
// call itself and returns answered. With only a delay it returns the delay: the
// caller processes the request and then waits before answering, which is the
// "timeout, but DOKU processed it" case.
func (s *Server) runScenario(w http.ResponseWriter, path, service string) (delay time.Duration, answered bool) {
	s.mu.Lock()
	sc := s.scenarios[path]
	if sc == nil {
		s.mu.Unlock()
		return 0, false
	}
	run := *sc
	if sc.Times--; sc.Times == 0 {
		delete(s.scenarios, path)
	}
	s.mu.Unlock()

	delay = time.Duration(run.DelayMS) * time.Millisecond
	if run.HTTPStatus == 0 {
		return delay, false
	}
	time.Sleep(delay)
	s.cfg.Logf("%s: scenario answered %d", strings.TrimPrefix(path, "/snap-adapter"), run.HTTPStatus)
	writeError(w, service, &apiError{run.HTTPStatus, run.CaseCode, run.ResponseMessage})
	return 0, true
}
