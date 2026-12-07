package client

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestConnectionHistoryReadsFullMetadataAboveDefaultResponseLimit(t *testing.T) {
	host := strings.Repeat("a", maxControlResponseSize+1)
	page := protocol.TrafficReport{Count: 19, Connections: []protocol.TrafficConnection{{Connection: protocol.Connection{Metadata: protocol.ConnectionMetadata{Host: host}}}}}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(page); err != nil {
			t.Logf("response interrupted: %v", err)
		}
	}))
	defer s.Close()
	c := NewHTTP(s.URL, "test", s.Client())
	got, err := c.TrafficHistory(t.Context(), protocol.TrafficQuery{Group: "connection", Limit: 2, Offset: 10})
	if err != nil || got.Count != 19 || len(got.Connections) != 1 || got.Connections[0].Connection.Metadata.Host != host {
		t.Fatalf("requested page incomplete: %v", err)
	}
	if _, err := c.TrafficHistory(t.Context(), protocol.TrafficQuery{Group: "program", Limit: 2}); err == nil {
		t.Fatal("ordinary query limit increased")
	}
}

func TestConnectionHistoryPageBudgetSplitsRowsBeforeAllowingLargeSingleRecord(t *testing.T) {
	// Announce a body one byte larger than the page budget without allocating it.
	// A single-row request proceeds to decode and therefore sees the transport error.
	cause := errors.New("fixture read stopped")
	c := NewHTTP("http://mihari", "test", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, ContentLength: connectionPageBytes + 1, Body: io.NopCloser(iotest.ErrReader(cause))}, nil
	})})
	for _, limit := range []int{2, 1} {
		_, err := c.TrafficHistory(t.Context(), protocol.TrafficQuery{Group: "connection", Limit: limit})
		if errors.Is(err, ErrTrafficPageTooLarge) != (limit == 2) || errors.Is(err, cause) != (limit == 1) {
			t.Fatalf("limit=%d: %v", limit, err)
		}
	}
}

func TestConnectionPageDecoderValidatesChunkedSizeAndTrailingInput(t *testing.T) {
	for _, tc := range []struct {
		body         string
		limit        int64
		large, valid bool
	}{
		{"{}", 2, false, true}, {"{}  ", 3, true, false}, {"{}  {}", 10, false, false}, {"{", 3, false, false},
	} {
		response := &http.Response{ContentLength: -1, Body: io.NopCloser(strings.NewReader(tc.body))}
		var report protocol.TrafficReport
		err := decodeTrafficPage(response, tc.limit, &report)
		if errors.Is(err, ErrTrafficPageTooLarge) != tc.large || (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
