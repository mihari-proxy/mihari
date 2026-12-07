// Package connection represents an observed proxy connection.
package connection

import (
	"time"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/mihomo"
)

// Metadata holds persisted endpoint and process evidence. Its JSON keys are part of the history format.
type Metadata struct {
	Network           string `json:"network,omitempty"`
	Type              string `json:"type,omitempty"`
	SourceIP          string `json:"source_ip,omitempty"`
	DestinationIP     string `json:"destination_ip,omitempty"`
	SourcePort        string `json:"source_port,omitempty"`
	DestinationPort   string `json:"destination_port,omitempty"`
	Host              string `json:"host,omitempty"`
	Process           string `json:"process,omitempty"`
	ProcessPath       string `json:"process_path,omitempty"`
	InboundName       string `json:"inbound_name,omitempty"`
	InboundUser       string `json:"inbound_user,omitempty"`
	SniffHost         string `json:"sniff_host,omitempty"`
	RemoteDestination string `json:"remote_destination,omitempty"`
}

// Record contains the last observed connection fields shared by live queries and history.
type Record struct {
	ID            string    `json:"id"`
	Start         time.Time `json:"start,omitzero"`
	Upload        int64     `json:"upload"`
	Download      int64     `json:"download"`
	UploadSpeed   int64     `json:"upload_speed,omitempty"`
	DownloadSpeed int64     `json:"download_speed,omitempty"`
	Chains        []string  `json:"chains,omitempty"`
	Rule          string    `json:"rule,omitempty"`
	RulePay       string    `json:"rule_payload,omitempty"`
	RateObserved  bool      `json:"rate_observed,omitempty"`
	Metadata      Metadata  `json:"metadata,omitzero"`
}

// Observe copies the supported connection evidence from a mihomo snapshot.
func Observe(c mihomo.Connection) Record {
	return Record{
		ID: c.ID, Start: c.Start, Upload: c.Upload, Download: c.Download,
		Chains: append([]string(nil), c.Chains...), Rule: c.Rule, RulePay: c.RulePay,
		Metadata: Metadata{
			Network: c.Metadata.Network, Type: c.Metadata.Type, SourceIP: c.Metadata.SourceIP,
			DestinationIP: c.Metadata.DestinationIP, SourcePort: c.Metadata.SourcePort,
			DestinationPort: c.Metadata.DestinationPort, Host: c.Metadata.Host,
			Process: c.Metadata.Process, ProcessPath: c.Metadata.ProcessPath,
			InboundName: c.Metadata.InboundName, InboundUser: c.Metadata.InboundUser,
			SniffHost: c.Metadata.SniffHost, RemoteDestination: c.Metadata.RemoteDestination,
		},
	}
}

// ControlConnection projects recorded evidence into the current local API.
func (r Record) ControlConnection() protocol.Connection {
	return protocol.Connection{ID: r.ID, Start: r.Start, Upload: r.Upload, Download: r.Download,
		UploadSpeed: r.UploadSpeed, DownloadSpeed: r.DownloadSpeed, Chains: r.Chains, Rule: r.Rule, RulePay: r.RulePay,
		Metadata: protocol.ConnectionMetadata(r.Metadata)}
}
