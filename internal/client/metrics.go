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
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// Strip a Prometheus label set ("name{a=\"b\"}") so labelled series are keyed
		// by metric name, and sum multiple series of the same metric.
		name := fields[0]
		if i := strings.IndexByte(name, '{'); i >= 0 {
			name = name[:i]
		}
		v, err := strconv.ParseFloat(fields[1], 64)
		if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
			out[name] += v
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
