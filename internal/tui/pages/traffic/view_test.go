package traffic

import (
	"strings"
	"testing"
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
)

func TestTrendDistinguishesStoppedFromSamplingGaps(t *testing.T) {
	q := protocol.TrafficQuery{From: time.Unix(0, 0), To: time.Unix(120, 0), Points: 3}
	points := []protocol.TrafficPoint{
		{Minute: 0, TrafficBytes: protocol.TrafficBytes{Download: 100}},
		{Minute: 60, Gap: true},
		{Minute: 120, Gap: true, Stopped: true},
	}
	got := trend(points, q)
	for _, want := range []string{"█!×", "! gap", "× stopped"} {
		if !strings.Contains(got, want) {
			t.Fatalf("trend %q missing %q", got, want)
		}
	}
	got = trend(points[2:], q)
	if strings.Contains(got, "! gap") || !strings.Contains(got, "× stopped") {
		t.Fatalf("stopped-only range: %q", got)
	}
}
