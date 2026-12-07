package mihomo

import (
	"errors"
	"strings"
	"testing"
)

func TestStatisticsReadBoundedExactSize(t *testing.T) {
	const doc = `{"connections":null,"uploadTotal":0,"downloadTotal":0}`
	for _, tc := range []struct {
		extra     string
		oversized bool
	}{{"", false}, {" ", true}} {
		var s statisticsSnapshot
		err := s.readBounded(strings.NewReader(doc+tc.extra), int64(len(doc)))
		if errors.Is(err, ErrStatisticsTooLarge) != tc.oversized || !tc.oversized && err != nil {
			t.Fatalf("extra %q: %v", tc.extra, err)
		}
	}
}
