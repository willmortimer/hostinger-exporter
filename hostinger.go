package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// ---- Hostinger API types ----

// MetricsResponse matches the actual Hostinger API structure (columns of data)
type MetricsResponse struct {
	CPU    *MetricSeries `json:"cpu_usage"`
	RAM    *MetricSeries `json:"ram_usage"`
	Disk   *MetricSeries `json:"disk_space"`
	NetIn  *MetricSeries `json:"incoming_traffic"`
	NetOut *MetricSeries `json:"outgoing_traffic"`
	Uptime *MetricSeries `json:"uptime"`
}

type MetricSeries struct {
	Unit  string             `json:"unit"`
	Usage map[string]float64 `json:"usage"` // Key is unix timestamp string
}

// VMInfo matches the /virtual-machines/{id} response
type VMInfo struct {
	ID       int64  `json:"id"`
	Memory   int64  `json:"memory"` // MB
	Disk     int64  `json:"disk"`   // MB
	CPUs     int64  `json:"cpus"`
	Hostname string `json:"hostname"`
	Plan     string `json:"plan"`
	OS       string `json:"os"` // Derived from template.name
	IP       string `json:"ip"` // Derived from ipv4[0].address
}

// MetricPoint represents a single consolidated data point for the exporter
type MetricPoint struct {
	Timestamp        time.Time
	CPUPercent       float64
	MemUsedBytes     float64
	DiskUsedBytes    float64
	NetReceiveBytes  float64
	NetTransmitBytes float64
	UptimeSeconds    float64
}

// getMetrics handles caching and API fetching
func (c *HostingerCollector) getMetrics(statusCodeOut *int) (*MetricPoint, error) {
	c.cacheMu.Lock()
	now := time.Now()
	// Check cache TTL
	if c.cache != nil && now.Sub(c.cacheAt) < c.cfg.CacheTTL {
		c.cacheMu.Unlock()
		// If cached, we assume last status was 200 (or we don't know, but 200 is fair for "serving data")
		// Actually, let's leave statusCodeOut as 0 or set to 200 if we want to signal "data is good".
		// But this metric is "Last API Status Code". If we use cache, we didn't call API.
		// So maybe we shouldn't emit it? Or emit the *last* one stored?
		// Simpler: fetchMetricsFromAPI returns it. If we use cache, we don't have a new code.
		// Let's return 0 or maybe -1 to indicate "cached"?
		// Prometheus gauges shouldn't flicker.
		// Let's store the last status code in the struct too?
		// For now, let's just return 0 if cached (no request made).
		return c.cache, nil
	}
	c.cacheMu.Unlock()

	// Cache expired or empty, fetch fresh data
	resp, code, err := c.fetchMetricsFromAPI(now)
	if statusCodeOut != nil {
		*statusCodeOut = code
	}
	if err != nil {
		return nil, err
	}

	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()

	// Double-check: if another goroutine updated the cache while we were fetching,
	// and that cache is fresher or valid, we might want to use it.
	// But since we just fetched *latest* data based on 'now', our data is likely
	// as good or better. However, to strictly avoid overwriting a newer fetch
	// if we raced:
	if c.cache != nil && c.cacheAt.After(now) {
		return c.cache, nil
	}

	// Transform column-based API response into a single latest row
	// Pass previous cache to implement Sample-and-Hold for sparse data
	point := c.extractLatestPoint(resp, c.cache)

	// Update cache
	c.cache = point
	c.cacheAt = now
	return point, nil
}

func (c *HostingerCollector) fetchMetricsFromAPI(now time.Time) (*MetricsResponse, int, error) {
	from := now.Add(-c.cfg.TimeWindow)
	url := fmt.Sprintf("%s/virtual-machines/%s/metrics?date_from=%s&date_to=%s",
		c.cfg.BaseURL,
		c.cfg.VMID,
		from.Format(time.RFC3339),
		now.Format(time.RFC3339),
	)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, 0, err
	}

	req.Header.Set("Authorization", "Bearer "+c.cfg.APIToken)
	req.Header.Set("Accept", "application/json")

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	duration := time.Since(start).Seconds()

	// Record scrape duration
	c.scrapeDuration.Set(duration)

	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	// Update request counter
	c.apiRequestsTotal.WithLabelValues(strconv.Itoa(resp.StatusCode), "metrics").Inc()

	if resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("Hostinger metrics HTTP %s", resp.Status)
	}

	var m MetricsResponse
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, resp.StatusCode, err
	}

	return &m, resp.StatusCode, nil
}

// getVMInfo fetches static VM details (Memory, Disk totals)
func (c *HostingerCollector) getVMInfo() (*VMInfo, error) {
	c.vmInfoMu.Lock()
	defer c.vmInfoMu.Unlock()

	// Cache for 1 hour
	if c.vmInfo != nil && time.Since(c.vmInfoAt) < 1*time.Hour {
		return c.vmInfo, nil
	}

	url := fmt.Sprintf("%s/virtual-machines/%s", c.cfg.BaseURL, c.cfg.VMID)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Hostinger VM details HTTP %s", resp.Status)
	}

	// Helper structs for nested JSON parsing
	type Template struct {
		Name string `json:"name"`
	}
	type IPAddress struct {
		Address string `json:"address"`
	}
	var wrapper struct {
		ID       int64       `json:"id"`
		Memory   int64       `json:"memory"` // MB
		Disk     int64       `json:"disk"`   // MB
		CPUs     int64       `json:"cpus"`
		Hostname string      `json:"hostname"`
		Plan     string      `json:"plan"`
		Template Template    `json:"template"`
		IPv4     []IPAddress `json:"ipv4"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
		return nil, err
	}

	ip := "unknown"
	if len(wrapper.IPv4) > 0 {
		ip = wrapper.IPv4[0].Address
	}

	info := &VMInfo{
		ID:       wrapper.ID,
		Memory:   wrapper.Memory,
		Disk:     wrapper.Disk,
		CPUs:     wrapper.CPUs,
		Hostname: wrapper.Hostname,
		Plan:     wrapper.Plan,
		OS:       wrapper.Template.Name,
		IP:       ip,
	}

	c.vmInfo = info
	c.vmInfoAt = time.Now()

	return info, nil
}

// extractLatestPoint finds the most recent common timestamp across all series
// or just takes the latest available value for each metric independently (safer for sparse data)
// Uses previous point for Sample-and-Hold if a metric is missing
func (c *HostingerCollector) extractLatestPoint(resp *MetricsResponse, previous *MetricPoint) *MetricPoint {
	p := &MetricPoint{
		Timestamp: time.Now(), // Default to now if no data
	}
	if previous != nil {
		*p = *previous
	} else {
		// First run: ensure zeros
		p.Timestamp = time.Now()
	}

	// Helper to get latest value from a series map
	getLatest := func(s *MetricSeries) (float64, int64) {
		if s == nil || len(s.Usage) == 0 {
			return 0, 0
		}
		var maxTs int64
		var val float64
		for tsStr, v := range s.Usage {
			ts, err := strconv.ParseInt(tsStr, 10, 64)
			if err != nil {
				continue
			}
			if ts > maxTs {
				maxTs = ts
				val = v
			}
		}
		return val, maxTs
	}

	var ts int64

	// Helper to update a field if new data exists
	update := func(s *MetricSeries, field *float64, scale float64) {
		val, t := getLatest(s)
		if t > 0 {
			*field = val / scale
			if t > ts {
				ts = t
			}
		}
	}

	// Scale MB -> Bytes.
	// val / scale => val / (1/1024/1024) = val * 1024 * 1024
	mbToBytesScale := 1.0 / (1024.0 * 1024.0)

	update(resp.CPU, &p.CPUPercent, 1.0)
	update(resp.RAM, &p.MemUsedBytes, mbToBytesScale)
	update(resp.Disk, &p.DiskUsedBytes, mbToBytesScale)
	update(resp.NetIn, &p.NetReceiveBytes, 1.0)
	update(resp.NetOut, &p.NetTransmitBytes, 1.0)
	// API says milliseconds, Prometheus wants seconds
	update(resp.Uptime, &p.UptimeSeconds, 1000.0)

	if ts > 0 {
		p.Timestamp = time.Unix(ts, 0)
	}

	return p
}
