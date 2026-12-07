package server

import (
	"context"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"net/http"
)

type trafficHistoryAPI interface {
	TrafficHistory(context.Context, protocol.TrafficQuery) (protocol.TrafficReport, error)
}

func (s *Server) trafficHistory(w http.ResponseWriter, r *http.Request) {
	owner, ok := s.runtime.(trafficHistoryAPI)
	if !ok {
		s.writeControlError(r.Context(), w, protocol.APIError{Code: protocol.CodeInvalidState, Message: "Traffic history is unavailable"})
		return
	}
	var q protocol.TrafficQuery
	if !s.decodeControlJSON(w, r, &q) {
		return
	}
	result, err := owner.TrafficHistory(r.Context(), q)
	if err != nil {
		s.writeControlError(r.Context(), w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
