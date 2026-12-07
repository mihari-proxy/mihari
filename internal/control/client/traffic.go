package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/diagnostics"
)

// ErrTrafficPageTooLarge indicates that a sampled connection page needs fewer rows.
var ErrTrafficPageTooLarge = errors.New("sampled connection page exceeds the response size limit")

const (
	connectionPageBytes = 16 << 20
	// With a single connection left the page cannot be split further. Use the
	// controller snapshot budget so an unusually large sampled field is readable.
	singleConnectionBytes = 1 << 30
)

// TrafficHistory queries aggregated usage for the selected minutes and dimensions.
func (c *Client) TrafficHistory(ctx context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	var result protocol.TrafficReport
	const path = "/v1/traffic/history/query"
	if q.Group != "connection" {
		err := c.doRuntime(ctx, http.MethodPost, path, q, &result)
		return result, err
	}
	limit := int64(connectionPageBytes)
	if q.Limit == 1 {
		limit = singleConnectionBytes
	}
	outcome := c.doRuntimeOutcome(ctx, http.MethodPost, path, q, &result, limit, runtimeRequestOptions{decodeResponse: func(response *http.Response) error {
		return decodeTrafficPage(response, limit, &result)
	}})
	if errors.Is(outcome.err, ErrTrafficPageTooLarge) && q.Limit > 1 {
		return protocol.TrafficReport{}, outcome.err
	}
	err := c.reportRuntimeOutcome(ctx, outcome, "request_failed", "request_response")
	if err != nil {
		return protocol.TrafficReport{}, err
	}
	return result, nil
}

// decodeTrafficPage reads the report directly from the bounded body. Keeping
// a second ReadAll copy is particularly expensive for large connection fields.
func decodeTrafficPage(response *http.Response, limit int64, report *protocol.TrafficReport) error {
	tooLarge := func() error {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: ErrTrafficPageTooLarge.Error()}, ErrTrafficPageTooLarge)
	}
	if response.ContentLength > limit {
		return tooLarge()
	}
	body := &io.LimitedReader{R: response.Body, N: limit + 1}
	dec := json.NewDecoder(body)
	err := dec.Decode(report)
	if err == nil {
		// Require a single JSON document, including chunked HTTP responses.
		if _, tailErr := dec.Token(); !errors.Is(tailErr, io.EOF) {
			if tailErr == nil {
				tailErr = errors.New("unexpected trailing JSON value")
			}
			err = tailErr
		}
	}
	if body.N == 0 {
		return tooLarge()
	}
	if err != nil {
		return diagnostics.Wrap(protocol.APIError{Code: protocol.CodeDataFailure, Message: "invalid traffic history response"}, err)
	}
	return nil
}
