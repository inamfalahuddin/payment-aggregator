package doku

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type tokenResponse struct {
	result
	AccessToken    string `json:"accessToken"`
	TokenType      string `json:"tokenType"`
	ExpiresIn      int    `json:"expiresIn"` // DOKU's example is the number 900
	AdditionalInfo string `json:"additionalInfo"`
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	clientID, ts := r.Header.Get("X-CLIENT-KEY"), r.Header.Get("X-TIMESTAMP")
	// DOKU answers an invalid timestamp and an unknown client the same way.
	if _, err := time.Parse(time.RFC3339, ts); err != nil || clientID != s.cfg.ClientID {
		writeError(w, svcToken, errTokenClient)
		return
	}
	if !verifyTokenSignature(s.cfg.PublicKey, clientID, ts, r.Header.Get("X-SIGNATURE")) {
		writeError(w, svcToken, errTokenSignature)
		return
	}
	var req struct {
		GrantType string `json:"grantType"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || json.Unmarshal(body, &req) != nil {
		writeError(w, svcToken, errFormat("body"))
		return
	}
	if req.GrantType == "" {
		writeError(w, svcToken, errMandatory("grantType"))
		return
	}
	if req.GrantType != "client_credentials" {
		writeError(w, svcToken, errFormat("grantType"))
		return
	}

	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := hex.EncodeToString(raw)
	now := s.cfg.Now()
	s.mu.Lock()
	s.tokens[token] = now.Add(tokenTTL)
	s.mu.Unlock()

	w.Header().Set("X-CLIENT-KEY", clientID)
	w.Header().Set("X-TIMESTAMP", formatTime(now))
	writeJSON(w, http.StatusOK, tokenResponse{
		result:      result{responseCode(http.StatusOK, svcToken, "00"), msgTokenSuccess},
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   int(tokenTTL / time.Second),
	})
}
