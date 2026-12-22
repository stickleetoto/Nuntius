package history

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/daylog"
)

type Format string

const (
	CSV    Format = "csv"
	NDJSON Format = "ndjson"

	exportPage = 5000
)

var csvHeader = []string{"measurement_id", "node_id", "target", "family", "metric", "unit", "at", "interval_seconds", "attempts", "values", "failures"}

// Export writes matching measurements in time order. It holds one page in
// memory, whatever the size of the result.
func (s *Store) Export(ctx context.Context, w io.Writer, f Filter, r daylog.Range, format Format) (written, damaged int, err error) {
	var write func(model.Measurement) error
	var flush func() error
	switch format {
	case CSV:
		out := csv.NewWriter(w)
		if err := out.Write(csvHeader); err != nil {
			return 0, 0, err
		}
		write = func(m model.Measurement) error { return out.Write(csvRow(m)) }
		flush = func() error { out.Flush(); return out.Error() }
	case NDJSON:
		out := bufio.NewWriter(w)
		encoder := json.NewEncoder(out)
		write = func(m model.Measurement) error { return encoder.Encode(m) }
		flush = out.Flush
	default:
		return 0, 0, fmt.Errorf("format must be %s or %s", CSV, NDJSON)
	}
	for cursor := ""; ; {
		page, err := s.Measurements(ctx, f, r, cursor, exportPage)
		if err != nil {
			return written, damaged, errors.Join(err, flush())
		}
		for _, m := range page.Measurements {
			if err := write(m); err != nil {
				return written, damaged, err
			}
			written++
		}
		// A day that spans several pages is read again for each of them.
		damaged = max(damaged, page.Damaged)
		if err := flush(); err != nil {
			return written, damaged, err
		}
		if cursor = page.Next; cursor == "" {
			return written, damaged, nil
		}
	}
}

func csvRow(m model.Measurement) []string {
	values := make([]string, len(m.Values))
	for i, v := range m.Values {
		values[i] = strconv.FormatFloat(v, 'g', -1, 64)
	}
	failures := []string{}
	for _, code := range slices.Sorted(maps.Keys(m.Failures)) {
		failures = append(failures, code+"="+strconv.Itoa(m.Failures[code]))
	}
	return []string{m.ID, m.NodeID, m.Target, m.Family, m.Metric, m.Unit, m.At.UTC().Format(time.RFC3339Nano),
		strconv.Itoa(m.IntervalSeconds), strconv.Itoa(m.Attempts), strings.Join(values, ";"), strings.Join(failures, ";")}
}

// ReadExport calls visit for each measurement of an exported file.
func ReadExport(r io.Reader, format Format, visit func(model.Measurement) error) error {
	next, err := exportReader(r, format)
	if err != nil {
		return err
	}
	for n := 1; ; n++ {
		m, err := next()
		if err == io.EOF {
			return nil
		}
		if err == nil {
			err = Validate(m)
		}
		if err == nil {
			err = visit(m)
		}
		if err != nil {
			return fmt.Errorf("measurement %d: %w", n, err)
		}
	}
}

func exportReader(r io.Reader, format Format) (func() (model.Measurement, error), error) {
	switch format {
	case NDJSON:
		decoder := json.NewDecoder(r)
		return func() (m model.Measurement, err error) { return m, decoder.Decode(&m) }, nil
	case CSV:
		reader := csv.NewReader(r)
		header, err := reader.Read()
		if err != nil || !slices.Equal(header, csvHeader) {
			return nil, errors.New("file has no Nuntius export header")
		}
		return func() (model.Measurement, error) {
			row, err := reader.Read()
			if err != nil {
				return model.Measurement{}, err
			}
			return parseRow(row)
		}, nil
	}
	return nil, fmt.Errorf("format must be %s or %s", CSV, NDJSON)
}

func parseRow(row []string) (model.Measurement, error) {
	m := model.Measurement{ID: row[0], Series: model.Series{NodeID: row[1], Target: row[2], Family: row[3], Metric: row[4], Unit: row[5]}}
	var errs [3]error
	m.At, errs[0] = time.Parse(time.RFC3339Nano, row[6])
	m.IntervalSeconds, errs[1] = strconv.Atoi(row[7])
	m.Attempts, errs[2] = strconv.Atoi(row[8])
	if err := errors.Join(errs[:]...); err != nil {
		return m, err
	}
	if row[9] != "" {
		for _, text := range strings.Split(row[9], ";") {
			v, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return m, err
			}
			m.Values = append(m.Values, v)
		}
	}
	if row[10] != "" {
		m.Failures = map[string]int{}
		for _, text := range strings.Split(row[10], ";") {
			code, count, _ := strings.Cut(text, "=")
			n, err := strconv.Atoi(count)
			if err != nil {
				return m, err
			}
			m.Failures[code] = n
		}
	}
	return m, nil
}
