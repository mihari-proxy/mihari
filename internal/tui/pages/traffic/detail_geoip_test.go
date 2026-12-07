package traffic

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

type geoDetailClient struct {
	exampleClient
	addresses []string
}

func (c *geoDetailClient) LookupGeoIP(_ context.Context, q protocol.GeoIPLookupRequest) (protocol.GeoIPLookupResult, error) {
	c.addresses = q.Addresses
	return protocol.GeoIPLookupResult{Records: []protocol.GeoIPRecord{
		{Address: "192.0.2.8", CountryCode: "GB", ASN: 64496, Organization: "Example destination"},
		{Address: "203.0.113.9", CountryCode: "JP", ASN: 64497, Organization: "Example proxy"},
	}}, nil
}

func TestHistoricalDetailResolvesBothEndpointsAndDiscardsClosedDialogReply(t *testing.T) {
	client := new(geoDetailClient)
	m := New(client, func() (context.Context, context.CancelFunc) { return context.WithCancel(t.Context()) })
	m.SetSize(120, 54)
	m.active = true
	m.detail = &rankDetail{query: protocol.TrafficQuery{Group: "connection"}, report: protocol.TrafficReport{Connections: []protocol.TrafficConnection{{Connection: protocol.Connection{ID: "observed", Metadata: protocol.ConnectionMetadata{SourceIP: "127.0.0.1", DestinationIP: "192.0.2.8", RemoteDestination: "203.0.113.9:443"}}}}}}
	open := func() tea.Cmd { _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); return cmd }
	cmd := open()
	if cmd == nil {
		t.Fatal("opening a sampled connection did not request the endpoint GeoIP records")
	}
	previous := cmd()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	cmd = open()
	m.Update(previous)
	panel := func() string { return m.detail.connection.Panel(104, 54) }
	if strings.Contains(panel(), "Example proxy") {
		t.Fatal("stale GeoIP applied to a reopened dialog")
	}
	m.Update(cmd())
	if !slices.Equal(client.addresses, []string{"192.0.2.8", "203.0.113.9"}) {
		t.Fatal(client.addresses)
	}
	for _, want := range []string{"AS64496", "Example destination", "AS64497", "Example proxy"} {
		if !strings.Contains(panel(), want) {
			t.Fatalf("missing %s in historical detail", want)
		}
	}
}
