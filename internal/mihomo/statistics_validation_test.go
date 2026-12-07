package mihomo

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStatisticsBadCountersDiscardWholeSample(t *testing.T) {
	for _, body := range []string{`{"connections":[],"uploadTotal":null,"downloadTotal":0}`, `{"connections":[{"id":"one"},{"id":"one"}],"uploadTotal":1,"downloadTotal":1}`} {
		var s statisticsSnapshot
		if err := s.read(strings.NewReader(body)); err == nil {
			t.Fatalf("accepted invalid snapshot %s", body)
		}
	}
}
func TestStatisticsDecoderAcceptsArrayOfRealTrackerFields(t *testing.T) {
	data := `{"uploadTotal":0,"downloadTotal":1,"connections":[{"id":"one","providerChains":["work"],"metadata":{"process":"browser","sourcePort":"12","inboundIP":"127.0.0.1","inboundPort":"7890"}}]}`
	var s statisticsSnapshot
	if err := s.read(strings.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(s.Connections[0].ProviderChains)
	if err != nil || string(raw) != `["work"]` || s.Connections[0].Metadata.InboundPort != "7890" {
		t.Fatalf("provider or endpoint not decoded: %+v", s)
	}
}
