package mihomo

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestStatisticsBadCountersDiscardWholeSample(t *testing.T) {
	for _, body := range []string{`{"connections":[],"uploadTotal":null,"downloadTotal":0}`, `{"connections":[{"id":"one"},{"id":"one"}],"uploadTotal":1,"downloadTotal":1}`, `{"connections":[{"id":"good"},{"id":"bad","download":-1}],"uploadTotal":0,"downloadTotal":0}`, `{"connections":[{"id":"bad","upload":-1}],"uploadTotal":0,"downloadTotal":0}`, `{"connections":[],"uploadTotal":-1,"downloadTotal":0}`, `{"connections":[],"uploadTotal":0,"downloadTotal":-1}`, `{"connections":[{"id":""}],"uploadTotal":0,"downloadTotal":0}`} {
		client := NewClient("http://fixture", "", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})})
		got, err := client.StatisticsSnapshot(t.Context())
		if err == nil || len(got.Connections) != 0 || got.UploadTotal != 0 || got.DownloadTotal != 0 {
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
