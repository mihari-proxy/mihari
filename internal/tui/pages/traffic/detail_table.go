package traffic

import (
	"net"

	"github.com/mihari-proxy/mihari/internal/control/protocol"
	"github.com/mihari-proxy/mihari/internal/traffic/usagefmt"
	"github.com/mihari-proxy/mihari/internal/tui/pages/connections"
	"github.com/mihari-proxy/mihari/internal/tui/ui"
)

func detailColumns(group string, width int) ([]ui.TableColumn, []int) {
	title := groupNames[group]
	if group == "connection" {
		title = "Destination"
	}
	columns := []ui.TableColumn{{ID: "name", Title: title, MinWidth: 14, Flex: 3}}
	if group == "connection" {
		columns = append(columns, ui.TableColumn{ID: "process", Title: "Process", MinWidth: 10, Flex: 1, Priority: 3}, ui.TableColumn{ID: "chain", Title: "Proxy chain", MinWidth: 13, Flex: 2, Priority: 2}, ui.TableColumn{ID: "rule", Title: "Rule", MinWidth: 10, Flex: 1, Priority: 1})
	}
	columns = append(columns, ui.TableColumn{ID: "upload", Title: "Upload", MinWidth: 10, Align: ui.AlignRight}, ui.TableColumn{ID: "download", Title: "Download", MinWidth: 10, Align: ui.AlignRight})
	return ui.FitPriorityColumns(columns, width, 2)
}

func (m *Model) detailRow(i int, columns []ui.TableColumn, widths []int) string {
	d := m.detail
	var c protocol.Connection
	var usage protocol.TrafficBytes
	var name string
	if d.query.Group == "connection" {
		r := d.report.Connections[i]
		c, usage = r.Connection, r.TrafficBytes
		name = c.Metadata.Host
		if name == "" {
			name = c.Metadata.DestinationIP
		}
		if name != "" && c.Metadata.DestinationPort != "" {
			name = net.JoinHostPort(name, c.Metadata.DestinationPort)
		}
		if name == "" {
			name = c.ID
		}
	} else {
		r := d.report.Rows[i]
		name, usage = r.Label, r.TrafficBytes
	}
	cells := make([]string, len(columns))
	for j, col := range columns {
		var value string
		switch col.ID {
		case "name":
			value = rankingLabel(d.query.Group, name, widths[j])
		case "process":
			value = plain(c.Metadata.Process)
			if value == "" {
				value = rankingLabel("program", c.Metadata.ProcessPath, widths[j])
			}
		case "chain", "rule":
			value = plain(connections.ColumnText(c, col.ID))
		case "upload":
			value = m.theme.Success.Render(usagefmt.Amount(uint64(max(0, usage.Upload))))
		case "download":
			value = m.theme.Info.Render(usagefmt.Amount(uint64(max(0, usage.Download))))
		}
		if value == "" {
			value = ui.MissingValue
		}
		cells[j] = ui.PadCell(value, widths[j], col.Align)
	}
	line := ui.FocusPrefix(i == d.cursor) + ui.JoinCells(cells, 2)
	if i == d.cursor {
		return ui.ApplyFocusStyle(line, m.theme.RowFocus)
	}
	return line
}
