package protocol

import "time"

// TrafficPreferences controls collection and the initial history view.
type TrafficPreferences struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds"`
	RetentionDays   int  `json:"retention_days"`
	IncludeLAN      bool `json:"include_lan"`
}

// DefaultTrafficPreferences leaves older installations idle.
func DefaultTrafficPreferences() TrafficPreferences {
	return TrafficPreferences{IntervalSeconds: 5, RetentionDays: 30}
}

// TrafficQuery selects inclusive minute endpoints, dimensions and one page of ranked results.
type TrafficQuery struct {
	From       time.Time         `json:"from"`
	To         time.Time         `json:"to"`
	IncludeLAN bool              `json:"include_lan"`
	Outbound   string            `json:"outbound"`
	Group      string            `json:"group"`
	Sort       string            `json:"sort"`
	Ascending  bool              `json:"ascending"`
	Filters    map[string]string `json:"filters,omitempty"`
	Offset     int               `json:"offset,omitempty"`
	Limit      int               `json:"limit,omitempty"`
	Points     int               `json:"points,omitempty"`
}

// TrafficBytes separates uploaded and downloaded usage.
type TrafficBytes struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
}

// TrafficRow carries the opaque filter key used to drill down from a displayed label.
type TrafficRow struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	TrafficBytes
}

// TrafficPoint is one display bucket; a gap can coexist with observed bytes.
type TrafficPoint struct {
	Stopped bool  `json:"stopped,omitempty"`
	Minute  int64 `json:"minute"`
	Gap     bool  `json:"gap,omitempty"`
	TrafficBytes
}

// TrafficReport contains whole-core counters alongside the separately filtered usage.
type TrafficReport struct {
	Schema        string         `json:"schema"`
	Enabled       bool           `json:"enabled"`
	LastSample    time.Time      `json:"last_sample,omitzero"`
	LastSaved     time.Time      `json:"last_saved,omitzero"`
	Earliest      time.Time      `json:"earliest,omitzero"`
	SaveError     string         `json:"save_error,omitempty"`
	SampleError   string         `json:"sample_error,omitempty"`
	Core          TrafficBytes   `json:"core"`
	Filtered      TrafficBytes   `json:"filtered"`
	UnknownSource TrafficBytes   `json:"unknown_source"`
	Rows          []TrafficRow   `json:"rows"`
	Count         int            `json:"count"`
	Trend         []TrafficPoint `json:"trend"`
}
