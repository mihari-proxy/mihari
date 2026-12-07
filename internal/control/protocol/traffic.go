package protocol

import "time"

// MaxTrafficRetentionDays bounds saved and queried retention policies.
const MaxTrafficRetentionDays = 1_000_000

// TrafficIntervals returns the supported observation intervals in seconds.
func TrafficIntervals() [4]int { return [4]int{1, 5, 15, 30} }

// ValidTrafficRetention checks the inclusive range for local calendar days.
func ValidTrafficRetention(days int) bool { return days >= 1 && days <= MaxTrafficRetentionDays }

// TrafficPreferences controls collection and the initial history view.
type TrafficPreferences struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"interval_seconds"`
	RetentionDays   int  `json:"retention_days"`
	IncludeLAN      bool `json:"include_lan"`
}

// DefaultTrafficPreferences leaves older installations idle.
func DefaultTrafficPreferences() TrafficPreferences {
	return TrafficPreferences{IntervalSeconds: TrafficIntervals()[0], RetentionDays: 30}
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
	Search     string            `json:"search,omitempty"`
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

// TrafficConnection carries the latest matching snapshot and the bytes attributable
// to this connection within the selected minutes and dimensions.
type TrafficConnection struct {
	Connection   Connection `json:"connection"`
	LastObserved time.Time  `json:"last_observed"`
	// RateObserved distinguishes a measured zero transfer rate from missing consecutive observations.
	RateObserved bool `json:"rate_observed,omitempty"`
	TrafficBytes
}

// TrafficPoint is one display bucket. Minute is its start in Unix seconds on a minute boundary.
// A gap can coexist with observed bytes.
type TrafficPoint struct {
	Stopped bool  `json:"stopped,omitempty"`
	Minute  int64 `json:"minute"`
	Gap     bool  `json:"gap,omitempty"`
	TrafficBytes
}

// TrafficReport contains whole-core counters alongside the separately filtered usage.
type TrafficReport struct {
	Schema        string              `json:"schema"`
	Enabled       bool                `json:"enabled"`
	LastSample    time.Time           `json:"last_sample,omitzero"`
	LastSaved     time.Time           `json:"last_saved,omitzero"`
	Earliest      time.Time           `json:"earliest,omitzero"`
	SaveError     string              `json:"save_error,omitempty"`
	SampleError   string              `json:"sample_error,omitempty"`
	Core          TrafficBytes        `json:"core"`
	Filtered      TrafficBytes        `json:"filtered"`
	UnknownSource TrafficBytes        `json:"unknown_source"`
	Rows          []TrafficRow        `json:"rows"`
	Count         int                 `json:"count"`
	Connections   []TrafficConnection `json:"connections,omitempty"`
	Trend         []TrafficPoint      `json:"trend"`
}
