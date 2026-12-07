package protocol

// DefaultLatencyTestConcurrency preserves the existing per-TUI scheduling limit.
const DefaultLatencyTestConcurrency = 5

// MaxLatencyTestConcurrency bounds simultaneous latency requests per TUI.
const MaxLatencyTestConcurrency = 50

// DefaultObservationReuseSeconds is the instance display observation lifetime.
const DefaultObservationReuseSeconds = 3

// MaxObservationReuseSeconds bounds display observation reuse.
const MaxObservationReuseSeconds = 5

type TUIPreferences struct {
	Traffic     *TrafficPreferences     `json:"traffic,omitempty"`
	Performance *PerformancePreferences `json:"performance,omitempty"`
	WarningOutcome
	Schema             string            `json:"schema"`
	Revision           uint64            `json:"revision"`
	ConnectionsColumns []string          `json:"connections_columns"`
	Proxies            *ProxyPreferences `json:"proxies,omitempty"`
	// LogLevels contains the daemon's saved display selection, not its logging threshold.
	LogLevels []string `json:"log_levels,omitempty"`
}

// PerformancePreferences controls instance-wide display observation policy.
// A supplied block replaces both fields; omitted scalar fields use their JSON
// zero values, including zero seconds (no completed-result reuse).
// Omit the whole block on PATCH to preserve the saved policy.
type PerformancePreferences struct {
	ControllerOwnerDetection bool `json:"controller_owner_detection"`
	ObservationReuseSeconds  int  `json:"observation_reuse_seconds"`
}

// ProxyPreferences controls page presentation and automatic latency tests.
type ProxyPreferences struct {
	ExtraLatency    bool `json:"extra_latency"`
	AutoLatencyTest bool `json:"auto_latency_test"`
	// LatencyTestConcurrency is optional; zero preserves the saved value on PATCH.
	LatencyTestConcurrency int `json:"latency_test_concurrency,omitempty"`
}

// EffectiveProxies supplies the defaults when an older server omits the block.
func (p TUIPreferences) EffectiveProxies() ProxyPreferences {
	value := ProxyPreferences{ExtraLatency: true, AutoLatencyTest: true}
	if p.Proxies != nil {
		value = *p.Proxies
	}
	if value.LatencyTestConcurrency < 1 || value.LatencyTestConcurrency > MaxLatencyTestConcurrency {
		value.LatencyTestConcurrency = DefaultLatencyTestConcurrency
	}
	return value
}

// EffectiveTraffic supplies idle defaults for older daemon snapshots.
func (p TUIPreferences) EffectiveTraffic() TrafficPreferences {
	if p.Traffic != nil {
		return *p.Traffic
	}
	return DefaultTrafficPreferences()
}

type UpdateTUIPreferencesRequest struct {
	TrafficIncludeLAN  *bool                   `json:"traffic_include_lan,omitempty"`
	Traffic            *TrafficPreferences     `json:"traffic,omitempty"`
	Performance        *PerformancePreferences `json:"performance,omitempty"`
	OperationID        string                  `json:"operation_id"`
	IfRevision         *uint64                 `json:"if_revision,omitempty"`
	ConnectionsColumns []string                `json:"connections_columns"`
	Proxies            *ProxyPreferences       `json:"proxies,omitempty"`
	// LogLevels preserves the saved selection when nil; an explicit empty list is invalid.
	LogLevels []string `json:"log_levels,omitzero"`
}

// EffectivePerformance supplies instance defaults for older snapshots.
func (p TUIPreferences) EffectivePerformance() PerformancePreferences {
	if p.Performance == nil {
		return PerformancePreferences{ObservationReuseSeconds: DefaultObservationReuseSeconds}
	}
	return *p.Performance
}
