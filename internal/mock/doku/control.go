package doku

import (
	"fmt"
	"net/http"
)

// The /__mock endpoints are not part of DOKU. They play the customer's side,
// which DOKU's sandbox offers through its web simulator.
func (s *Server) controlRoutes() {
	s.mux.HandleFunc("GET /__mock/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	s.mux.HandleFunc("GET /__mock/qris/{ref}", s.control(func(*transaction) {}, false))
	s.mux.HandleFunc("POST /__mock/qris/{ref}/pay", s.control(func(tx *transaction) {
		tx.Status = statusSuccess
		tx.PaidAt = s.cfg.Now()
		s.seq++
		tx.ApprovalCode = fmt.Sprintf("%06d", s.seq%1000000)
	}, true))
	s.mux.HandleFunc("POST /__mock/qris/{ref}/fail", s.control(func(tx *transaction) {
		tx.Status = statusFailed
	}, true))
	s.mux.HandleFunc("POST /__mock/scenarios", s.addScenario)
	s.mux.HandleFunc("DELETE /__mock/scenarios", s.clearScenarios)
}

// control looks up {ref} (the partnerReferenceNo), applies change and returns
// the transaction. needPending refuses a change to a QR that is already final.
func (s *Server) control(change func(*transaction), needPending bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		tx := s.find(s.cfg.MerchantID, r.PathValue("ref"), "", s.cfg.Now())
		if tx == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown partnerReferenceNo"})
			return
		}
		if needPending && tx.Status != statusPending {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "transaction is " + statusDesc[tx.Status]})
			return
		}
		change(tx)
		writeJSON(w, http.StatusOK, tx)
	}
}
