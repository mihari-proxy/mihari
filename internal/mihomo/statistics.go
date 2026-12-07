package mihomo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// StatisticsSnapshot reads the active connections without buffering the full response body.
func (c *Client) StatisticsSnapshot(ctx context.Context) (Connections, error) {
	var candidate statisticsSnapshot
	if err := c.do(ctx, http.MethodGet, "/connections", nil, nil, &candidate); err != nil {
		return Connections{}, err
	}
	return Connections(candidate), nil
}

const maxStatisticsBytes = 1024 << 20

// ErrStatisticsTooLarge identifies an entire snapshot rejected for exceeding the sampler budget.
var ErrStatisticsTooLarge = errors.New("statistics response exceeds 1024 MiB")

// Track non-EOF transport errors separately from JSON errors emitted by the decoder.
type statisticsReader struct {
	io.Reader
	readErr error
}

func (r *statisticsReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		r.readErr = err
	}
	return n, err
}

type statisticsSnapshot Connections

func (s *statisticsSnapshot) read(body io.Reader) error {
	return s.readBounded(body, maxStatisticsBytes)
}

func (s *statisticsSnapshot) readBounded(body io.Reader, limit int64) (resultErr error) {
	reader := &io.LimitedReader{R: body, N: limit + 1}
	defer func() {
		if reader.N == 0 {
			resultErr = ErrStatisticsTooLarge
		}
	}()
	d := json.NewDecoder(reader)
	if err := expectDelimiter(d, '{'); err != nil {
		return err
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("invalid snapshot field")
		}
		if seen[key] {
			return fmt.Errorf("duplicate snapshot field %q", key)
		}
		seen[key] = true
		switch key {
		case "connections":
			err = s.readConnections(d)
		case "uploadTotal":
			s.UploadTotal, err = decodeCounter(d)
		case "downloadTotal":
			s.DownloadTotal, err = decodeCounter(d)
		default:
			err = skipValue(d)
		}
		if err != nil {
			return err
		}
	}
	if err := expectDelimiter(d, '}'); err != nil {
		return err
	}
	if !seen["connections"] || !seen["uploadTotal"] || !seen["downloadTotal"] || s.UploadTotal < 0 || s.DownloadTotal < 0 {
		return errors.New("incomplete traffic counters")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("unexpected data following snapshot: %v", err)
	}
	return nil
}

func (s *statisticsSnapshot) readConnections(d *json.Decoder) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if tok != json.Delim('[') {
		return errors.New("invalid connections list")
	}
	ids := make(map[string]struct{})
	for d.More() {
		var conn Connection
		if err := d.Decode(&conn); err != nil {
			return err
		}
		if conn.ID == "" {
			return errors.New("missing connection ID")
		}
		if conn.Upload < 0 || conn.Download < 0 {
			return errors.New("invalid connection counters")
		}
		if _, exists := ids[conn.ID]; exists {
			return errors.New("duplicate connection in snapshot")
		}
		ids[conn.ID] = struct{}{}
		// Discard metadata unrelated to accounting before retaining the row.
		conn.Rule, conn.RulePay, conn.Metadata.Host, conn.Metadata.SniffHost, conn.Metadata.RemoteDestination = "", "", "", "", ""
		s.Connections = append(s.Connections, conn)
	}
	return expectDelimiter(d, ']')
}

func decodeCounter(d *json.Decoder) (int64, error) {
	var value *int64
	if err := d.Decode(&value); err != nil {
		return 0, err
	}
	if value == nil || *value < 0 {
		return 0, errors.New("invalid snapshot counter")
	}
	return *value, nil
}

func expectDelimiter(d *json.Decoder, want json.Delim) error {
	tok, err := d.Token()
	if err != nil {
		return err
	}
	if tok != want {
		return fmt.Errorf("expected delimiter %q", want)
	}
	return nil
}

func skipValue(d *json.Decoder) error {
	var depth int
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}
