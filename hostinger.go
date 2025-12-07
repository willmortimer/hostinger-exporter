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
func (c *HostingerCollector) getMetrics() (*MetricPoint, error) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()

	now := time.Now()
	// Check cache TTL
	if c.cache != nil && now.Sub(c.cacheAt) < c.cfg.CacheTTL {
		return c.cache, nil
	}

	// Cache expired or empty, fetch fresh data
	resp, err := c.fetchMetricsFromAPI(now)
	if err != nil {
		return nil, err
	}

	// Transform column-based API response into a single latest row
	// Pass previous cache to implement Sample-and-Hold for sparse data
	point := c.extractLatestPoint(resp, c.cache)

	// Update cache
	c.cache = point
	c.cacheAt = now
	return point, nil
}

func (c *HostingerCollector) fetchMetricsFromAPI(now time.Time) (*MetricsResponse, error) {
	from := now.Add(-c.cfg.TimeWindow)
	url := fmt.Sprintf("%s/virtual-machines/%s/metrics?date_from=%s&date_to=%s",
		c.cfg.BaseURL,
		c.cfg.VMID,
		from.Format(time.RFC3339),
		now.Format(time.RFC3339),
	)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+c.cfg.APIToken)
	req.Header.Set("Accept", "application/json")

	start := time.Now()
	resp, err := c.httpClient.Do(req)
	duration := time.Since(start).Seconds()

	// Record scrape duration
	c.scrapeDuration.Set(duration)

	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Hostinger metrics HTTP %s", resp.Status)
	}

	var m MetricsResponse
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return nil, err
	}

	return &m, nil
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
	var wrapper struct {
		ID       int64    `json:"id"`
		Memory   int64    `json:"memory"` // MB
		Disk     int64    `json:"disk"`   // MB
		CPUs     int64    `json:"cpus"`
		Hostname string   `json:"hostname"`
		Plan     string   `json:"plan"`
		Template Template `json:"template"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
		return nil, err
	}

	info := &VMInfo{
		ID:       wrapper.ID,
		Memory:   wrapper.Memory,
		Disk:     wrapper.Disk,
		CPUs:     wrapper.CPUs,
		Hostname: wrapper.Hostname,
		Plan:     wrapper.Plan,
		OS:       wrapper.Template.Name,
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
		// Initialize with previous known values (Sample-and-Hold)
		*p = *previous
		// Reset timestamp to current scrape (unless overwritten by new data) to ensure freshness?
		// Actually, if we are holding, we are effectively saying "this is still the value".
		// But let's let new timestamps override it if found.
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

	if val, t := getLatest(resp.CPU); t > 0 {
		p.CPUPercent = val
		if t > ts {
			ts = t
		}
	}

	if val, t := getLatest(resp.RAM); t > 0 {
		p.MemUsedBytes = val
		if t > ts {
			ts = t
		}
	}

	if val, t := getLatest(resp.Disk); t > 0 {
		p.DiskUsedBytes = val
		if t > ts {
			ts = t
		}
	}

	if val, t := getLatest(resp.NetIn); t > 0 {
		p.NetReceiveBytes = val
		if t > ts {
			ts = t
		}
	}

	if val, t := getLatest(resp.NetOut); t > 0 {
		p.NetTransmitBytes = val
		if t > ts {
			ts = t
		}
	}

	if val, t := getLatest(resp.Uptime); t > 0 {
		// API says milliseconds, Prometheus wants seconds
		p.UptimeSeconds = val / 1000.0
		if t > ts {
			ts = t
		}
	}

	if ts > 0 {
		p.Timestamp = time.Unix(ts, 0)
	}

	return p
}
