package client

import (
	"context"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"net/http"
)

// TrafficHistory queries aggregated usage for the selected minutes and dimensions.
func (c *Client) TrafficHistory(ctx context.Context, q protocol.TrafficQuery) (protocol.TrafficReport, error) {
	var result protocol.TrafficReport
	err := c.doRuntime(ctx, http.MethodPost, "/v1/traffic/history/query", q, &result)
	return result, err
}
