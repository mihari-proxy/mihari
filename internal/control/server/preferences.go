package server

import (
	"context"
	"net/http"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/preferences"
	runtimeapi "github.com/mihari-proxy/mihari/internal/runtime"
	"github.com/mihari-proxy/mihari/internal/state"
)

type preferencesAPI interface {
	Snapshot() state.Snapshot
	TUIPreferences() preferences.Preferences
	UpdateTUIPreferences(context.Context, runtimeapi.Operation, preferences.Update) (preferences.Preferences, error)
}

func (s *Server) preferencesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/preferences/tui", s.getTUIPreferences)
	mux.HandleFunc("PATCH /v1/preferences/tui", s.updateTUIPreferences)
}

func (s *Server) preferencesRuntime(ctx context.Context, writer http.ResponseWriter) (preferencesAPI, bool) {
	runtime, ok := s.runtime.(preferencesAPI)
	if !ok {
		s.writeControlError(ctx, writer, protocol.APIError{Code: protocol.CodeInvalidState, Message: "TUI preferences are unavailable"})
	}
	return runtime, ok
}

func (s *Server) getTUIPreferences(writer http.ResponseWriter, request *http.Request) {
	runtime, ok := s.preferencesRuntime(request.Context(), writer)
	if !ok {
		return
	}
	writeJSON(writer, http.StatusOK, tuiPreferencesDTO(runtime.TUIPreferences(), runtime.Snapshot().Revision))
}

func (s *Server) updateTUIPreferences(writer http.ResponseWriter, request *http.Request) {
	runtime, ok := s.preferencesRuntime(request.Context(), writer)
	if !ok {
		return
	}
	var body protocol.UpdateTUIPreferencesRequest
	if !s.decodeControlJSON(writer, request, &body) || !s.requireOperationID(request.Context(), writer, body.OperationID) {
		return
	}
	update := preferences.Update{TrafficIncludeLAN: body.TrafficIncludeLAN, Traffic: body.Traffic, ConnectionsColumns: body.ConnectionsColumns, LogLevels: body.LogLevels}
	if body.Performance != nil {
		update.Performance = &preferences.PerformancePreferences{ControllerOwnerDetection: body.Performance.ControllerOwnerDetection, ObservationReuseSeconds: body.Performance.ObservationReuseSeconds}
	}
	if body.Proxies != nil {
		update.Proxies = &preferences.ProxyPreferences{ExtraLatency: body.Proxies.ExtraLatency, AutoLatencyTest: body.Proxies.AutoLatencyTest, LatencyTestConcurrency: body.Proxies.LatencyTestConcurrency}
	}
	updated, err := runtime.UpdateTUIPreferences(request.Context(), runtimeapi.Operation{
		ID: body.OperationID, Source: "control", IfRevision: body.IfRevision,
	}, update)
	if err != nil {
		s.writeControlError(request.Context(), writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, tuiPreferencesDTO(updated, runtime.Snapshot().Revision))
}

func tuiPreferencesDTO(value preferences.Preferences, revision uint64) protocol.TUIPreferences {
	return protocol.TUIPreferences{
		Schema: "mihari/v1", Revision: revision, Traffic: &value.Traffic,
		Performance:        &protocol.PerformancePreferences{ControllerOwnerDetection: value.Performance.ControllerOwnerDetection, ObservationReuseSeconds: value.Performance.ObservationReuseSeconds},
		ConnectionsColumns: append([]string(nil), value.ConnectionsColumns...),
		Proxies:            &protocol.ProxyPreferences{ExtraLatency: value.Proxies.ExtraLatency, AutoLatencyTest: value.Proxies.AutoLatencyTest, LatencyTestConcurrency: value.Proxies.LatencyTestConcurrency},
		LogLevels:          append([]string(nil), value.LogLevels...),
	}
}
