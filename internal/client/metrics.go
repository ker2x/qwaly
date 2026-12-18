// metrics.go reads the server's Prometheus text metrics from /metrics and
// returns the numeric values by metric name.

package client

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Metrics reads the server's Prometheus text metrics from /metrics (host root,
// not under /v1) and returns the numeric values by metric name.
func (c *Client) Metrics(ctx context.Context) (map[string]float64, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil, err
	}
	u.Path = "/metrics"
	u.RawQuery = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	out := map[string]float64{}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, v, ok := parseMetricSample(line)
		if ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
			out[name] += v
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// parseMetricSample extracts a metric name and its numeric value. Label sets
// are skipped without splitting on whitespace inside quoted label values.
func parseMetricSample(line string) (string, float64, bool) {
	open := strings.IndexByte(line, '{')
	if open < 0 {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return "", 0, false
		}
		value, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return "", 0, false
		}
		return fields[0], value, true
	}

	name := strings.TrimSpace(line[:open])
	if name == "" {
		return "", 0, false
	}
	end := labelSetEnd(line, open+1)
	if end < 0 {
		return "", 0, false
	}
	fields := strings.Fields(line[end+1:])
	if len(fields) == 0 {
		return "", 0, false
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "", 0, false
	}
	return name, value, true
}

// labelSetEnd returns the closing brace outside quoted label values.
func labelSetEnd(s string, start int) int {
	inQuotes := false
	escaped := false
	for i := start; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inQuotes && c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			inQuotes = !inQuotes
			continue
		}
		if c == '}' && !inQuotes {
			return i
		}
	}
	return -1
}
