package traffic

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/tui/pages/connections"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

type detailGeoIPResult struct {
	generation uint64
	records    []protocol.GeoIPRecord
	err        error
}

func (r detailGeoIPResult) DiagnosticPage() ui.PageID { return ui.PageTraffic }
func (r detailGeoIPResult) Err() error                { return r.err }

func (m *Model) lookupDetailGeoIP(detail *connections.Detail) tea.Cmd {
	client, ok := m.client.(interface {
		LookupGeoIP(context.Context, protocol.GeoIPLookupRequest) (protocol.GeoIPLookupResult, error)
	})
	addresses := detail.GeoIPAddresses()
	if !ok || len(addresses) == 0 {
		detail.SetGeoIP(nil, nil)
		return nil
	}
	m.invalidate()
	ctx, cancel := m.contextFor()
	m.cancel = cancel
	gen := m.generation
	return func() tea.Msg {
		defer cancel()
		ctx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		res, err := client.LookupGeoIP(ctx, protocol.GeoIPLookupRequest{Addresses: addresses})
		return detailGeoIPResult{gen, res.Records, err}
	}
}
