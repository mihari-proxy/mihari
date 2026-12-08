package traffic

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/mihari-proxy/mihari/internal/platform"
	"io"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/mihomo"
)

// This transport replays one synthetic core snapshot through the production
// streaming decoder. Results measure daemon-side work, with no real OS discovery,
// core execution, IPC latency or SQLite I/O included.
type replaySnapshot []byte

func (r replaySnapshot) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(r)), Header: make(http.Header)}, nil
}

func BenchmarkTrafficSnapshot(b *testing.B) {
	const downloads = 1000
	const bytesPerFlow = 100
	at := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                      string
		continuous                int
		visible                   int
		wantProgram, wantInstance int64
	}{
		{"1000_active", 1000, 1000, 100000, 50000},
		{"1000_short_100_observed", 0, 100, 10000, 5000},
	} {
		b.Run(tc.name, func(b *testing.B) {
			baseline := mihomo.Connections{}
			next := mihomo.Connections{DownloadTotal: downloads * bytesPerFlow}
			for i := range tc.visible {
				conn := mihomo.Connection{ID: strconv.Itoa(i), Start: at.Add(time.Second), Chains: []string{"JP-01", "Select"}, Metadata: mihomo.ConnectionMetadata{Network: "tcp", Type: "Mixed", SourceIP: "127.0.0.1", SourcePort: strconv.Itoa(31000 + i), DestinationIP: "192.0.2.1", DestinationPort: "443", ProcessPath: "/fixture/browser"}}
				if i < tc.continuous {
					conn.Start = at.Add(-time.Minute)
					baseline.Connections = append(baseline.Connections, conn)
				}
				conn.Download = bytesPerFlow
				next.Connections = append(next.Connections, conn)
			}
			scope := Scope{PID: 38, Started: at.Add(-time.Hour), Subscription: "work", Nodes: map[string]bool{"JP-01": true}}
			var primed accounting
			seed := newBatch()
			primed.observe(at, scope, baseline, &seed)
			resolveBenchmarkSamples(&primed, &seed)
			payload, err := json.Marshal(next)
			if err != nil {
				b.Fatal(err)
			}
			client := mihomo.NewClient("http://fixture.test", "fixture", &http.Client{Transport: replaySnapshot(payload)})
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			var result batch
			// Copy the first successful baseline on each iteration so every sample
			// represents one five-second interval with the same known ground truth.
			for b.Loop() {
				a := primed
				result = newBatch()
				sample, err := client.StatisticsSnapshot(context.Background())
				if err != nil {
					b.Fatal(err)
				}
				a.observe(at.Add(5*time.Second), scope, sample, &result)
				b.StopTimer()
				resolveBenchmarkSamples(&a, &result)
				b.StartTimer()
			}
			var program, instance int64
			for f, v := range result.Facts {
				if f.ProgramKey != "" {
					program += v.Download
				}
				if f.Instance != "" || result.Resolved[f.Pending].Instance != "" {
					instance += v.Download
				}
			}
			const total = downloads * bytesPerFlow
			if program != tc.wantProgram || instance != tc.wantInstance || result.Core[at.Unix()].Download != total {
				b.Fatalf("fixture: core=%d program=%d instance=%d", result.Core[at.Unix()].Download, program, instance)
			}
			b.ReportMetric(100*float64(program)/total, "program-attributed-%")
			b.ReportMetric(100*float64(instance)/total, "instance-attributed-%")
		})
	}
}

// Half of the observed sockets have enough synthetic evidence for a unique PID.
func resolveBenchmarkSamples(a *accounting, b *batch) {
	for group := a.identities.take(128); len(group) > 0; group = a.identities.take(128) {
		found := make(map[string]platform.TrafficProcessMatch)
		for _, r := range group {
			port, _ := strconv.Atoi(r.SourcePort) // All ports in this fixture are decimal numbers.
			if port%2 == 0 {
				found[r.Key] = platform.TrafficProcessMatch{Instance: "PID synthetic"}
			}
		}
		a.identities.finish(group, found, false, b)
	}
}
