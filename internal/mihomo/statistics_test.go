package mihomo

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStatisticsSnapshot_LargeFrameAndProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" || r.URL.Path != "/connections" {
			t.Errorf("unexpected request")
		}
		_, err := fmt.Fprintf(w, `{"padding":"%s","connections":[{"id":"A","providerChains":["work"]}],"downloadTotal":13,"uploadTotal":7}`, strings.Repeat("a", maxResponseSize))
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	source, ok := any(NewClient(server.URL, "test", server.Client())).(interface {
		StatisticsSnapshot(context.Context) (Connections, error)
	})
	if !ok {
		t.Fatal("statistics sampling is unavailable")
	}
	snapshot, err := source.StatisticsSnapshot(t.Context())
	if err != nil || snapshot.DownloadTotal != 13 || len(snapshot.Connections) != 1 || len(snapshot.Connections[0].ProviderChains) != 1 || snapshot.Connections[0].ProviderChains[0] != "work" {
		t.Fatalf("snapshot %+v: %v", snapshot, err)
	}
}

func TestStatisticsSnapshot_InvalidTailDiscardsSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.WriteString(w, `{"connections":[{"id":"A"}],"downloadTotal":5,"uploadTotal":1}garbage`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	source, ok := any(NewClient(server.URL, "test", server.Client())).(interface {
		StatisticsSnapshot(context.Context) (Connections, error)
	})
	if !ok {
		t.Fatal("statistics sampling is unavailable")
	}
	snapshot, err := source.StatisticsSnapshot(t.Context())
	if err == nil || len(snapshot.Connections) != 0 {
		t.Fatalf("partial or successful sample %+v %v", snapshot, err)
	}
}

func TestStatisticsSnapshot_PreservesSampledConnectionDetails(t *testing.T) {
	var snapshot statisticsSnapshot
	err := snapshot.read(strings.NewReader(`{"uploadTotal":0,"downloadTotal":0,"connections":[{"id":"short","rule":"Domain","rulePayload":"example.test","metadata":{"host":"example.test","sniffHost":"cdn.example.test","remoteDestination":"203.0.113.1:443"}}]}`))
	if err != nil || len(snapshot.Connections) != 1 {
		t.Fatalf("sample: %+v, %v", snapshot, err)
	}
	c := snapshot.Connections[0]
	if c.Rule != "Domain" || c.RulePay != "example.test" || c.Metadata.Host != "example.test" || c.Metadata.SniffHost != "cdn.example.test" || c.Metadata.RemoteDestination != "203.0.113.1:443" {
		t.Fatalf("missing sampled detail: %+v", c)
	}
}
