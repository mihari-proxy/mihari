package mihomo

import (
	"errors"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

func TestStatisticsTransportFailureRetainsReadPhase(t *testing.T) {
	cause := errors.New("connection reset during response")
	client := NewClient("http://fixture", "", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(io.MultiReader(strings.NewReader(`{"connections":[`), iotest.ErrReader(cause)))}, nil
	})})
	got, err := client.StatisticsSnapshot(t.Context())
	var api protocol.APIError
	var failure *diagnostics.HTTPError
	if !errors.Is(err, cause) || !errors.As(err, &api) || api.Code != protocol.CodeUpstreamFailure || !errors.As(err, &failure) || failure.Phase != "read" || len(got.Connections) != 0 {
		t.Fatalf("lost transport classification: %+v %v", got, err)
	}
}
func TestStatisticsRejectsOversizedContentLengthBeforeRead(t *testing.T) {
	client := NewClient("http://fixture", "", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: maxStatisticsBytes + 1, Body: io.NopCloser(iotest.ErrReader(errors.New("body should not be read")))}, nil
	})})
	_, err := client.StatisticsSnapshot(t.Context())
	if !errors.Is(err, ErrStatisticsTooLarge) {
		t.Fatalf("oversized response: %v", err)
	}
}
