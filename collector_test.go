package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func TestCollect_HappyPath(t *testing.T) {
	// Mock JSON response matching real API structure
	mockMetrics := map[string]interface{}{
		"cpu_usage": map[string]interface{}{
			"unit": "%",
			"usage": map[string]float64{
				"1700000000": 37.5,
			},
		},
		"ram_usage": map[string]interface{}{
			"unit": "bytes",
			"usage": map[string]float64{
				"1700000000": 2048,
			},
		},
		"disk_space": map[string]interface{}{
			"unit": "bytes",
			"usage": map[string]float64{
				"1700000000": 10000,
			},
		},
		"incoming_traffic": map[string]interface{}{
			"unit": "bytes",
			"usage": map[string]float64{
				"1700000000": 123,
			},
		},
		"outgoing_traffic": map[string]interface{}{
			"unit": "bytes",
			"usage": map[string]float64{
				"1700000000": 456,
			},
		},
		"uptime": map[string]interface{}{
			"unit": "milliseconds",
			"usage": map[string]float64{
				"1700000000": 789000, // 789 seconds
			},
		},
	}
	metricsBytes, _ := json.Marshal(mockMetrics)

	mockVMInfo := `{"id": 123, "memory": 8192, "disk": 102400, "cpus": 2, "hostname": "test.com"}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/metrics") {
			w.Write(metricsBytes)
		} else {
			// VM Info
			w.Write([]byte(mockVMInfo))
		}
	}))
	defer server.Close()

	cfg := Config{
		APIToken: "test-token",
		BaseURL:  server.URL, // Point to mock server
		VMID:     "test-vm",
		CacheTTL: time.Second,
	}

	collector := NewHostingerCollector(cfg)

	// Collect metrics
	ch := make(chan prometheus.Metric)
	go func() {
		collector.Collect(ch)
		close(ch)
	}()

	count := 0
	for range ch {
		count++
	}

	// Expect 10 metrics:
	// 1 scrape_duration
	// 1 up
	// 2 totals (mem, disk)
	// 6 data metrics (cpu, mem, disk, net*2, uptime)
	// 1 api_last_status_code
	// 1 build_info
	// 1 api_requests_total (counter)
	// Total = 14
	if count != 14 {
		t.Errorf("Expected 14 metrics, got %d", count)
	}
}

func TestCaching(t *testing.T) {
	metricsCalls := 0
	infoCalls := 0
	// Minimal valid response to avoid decode errors
	validResp := `{"cpu_usage": {"usage": {"1700000000": 1}}}`
	validInfo := `{"id": 1}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/metrics") {
			metricsCalls++
			w.Write([]byte(validResp))
		} else {
			infoCalls++
			w.Write([]byte(validInfo))
		}
	}))
	defer server.Close()

	cfg := Config{
		APIToken: "test",
		BaseURL:  server.URL,
		VMID:     "123",
		CacheTTL: 200 * time.Millisecond,
	}
	c := NewHostingerCollector(cfg)

	ch := make(chan prometheus.Metric)

	// First collection
	go func() { c.Collect(ch); close(ch) }()
	for range ch {
	} // drain

	if metricsCalls != 1 {
		t.Errorf("Expected 1 metrics call, got %d", metricsCalls)
	}
	if infoCalls != 1 {
		t.Errorf("Expected 1 info call, got %d", infoCalls)
	}

	// Second collection (immediate) - metrics should be cached, info cached
	ch2 := make(chan prometheus.Metric)
	go func() { c.Collect(ch2); close(ch2) }()
	for range ch2 {
	}

	if metricsCalls != 1 {
		t.Errorf("Expected 1 metrics call (cached), got %d", metricsCalls)
	}
	if infoCalls != 1 {
		t.Errorf("Expected 1 info call (cached), got %d", infoCalls)
	}

	// Wait for Metrics TTL
	time.Sleep(300 * time.Millisecond)

	// Third collection - should fetch metrics again, info still cached (1 hour)
	ch3 := make(chan prometheus.Metric)
	go func() { c.Collect(ch3); close(ch3) }()
	for range ch3 {
	}

	if metricsCalls != 2 {
		t.Errorf("Expected 2 metrics calls (expiry), got %d", metricsCalls)
	}
	if infoCalls != 1 {
		t.Errorf("Expected 1 info call (long cache), got %d", infoCalls)
	}
}

func TestSampleAndHold(t *testing.T) {
	// 1. First call returns data
	resp1 := `{"cpu_usage": {"usage": {"100": 50}}}`
	// 2. Second call returns empty usage for CPU (sparse data)
	resp2 := `{"cpu_usage": {"usage": {}}}`

	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/metrics") {
			callCount++
			if callCount == 1 {
				w.Write([]byte(resp1))
			} else {
				w.Write([]byte(resp2))
			}
		} else {
			w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()

	cfg := Config{APIToken: "t", BaseURL: server.URL, VMID: "v", CacheTTL: time.Millisecond}
	c := NewHostingerCollector(cfg)

	// First scrape
	var code int
	c.getMetrics(&code)
	if c.cache.CPUPercent != 50 {
		t.Errorf("Expected CPU 50, got %f", c.cache.CPUPercent)
	}

	// Wait for TTL
	time.Sleep(10 * time.Millisecond)

	// Second scrape (empty response)
	c.getMetrics(&code)
	// Should hold previous value 50
	if c.cache.CPUPercent != 50 {
		t.Errorf("Expected held CPU 50, got %f", c.cache.CPUPercent)
	}
}

func TestErrorPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer server.Close()

	cfg := Config{APIToken: "t", BaseURL: server.URL, VMID: "v", CacheTTL: time.Second}
	c := NewHostingerCollector(cfg)

	ch := make(chan prometheus.Metric)
	go func() { c.Collect(ch); close(ch) }()

	count := 0
	for m := range ch {
		_ = m
		count++
	}
	// Expect 2 metrics: scrape_duration + up=0
	// Plus api_last_status_code + api_requests_total = 4
	if count != 4 {
		t.Errorf("Expected 4 metrics (duration + up=0 + api stats), got %d", count)
	}
}
