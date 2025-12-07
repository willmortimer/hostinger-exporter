package main

import (
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type HostingerCollector struct {
	cfg        Config
	httpClient *http.Client

	// Metrics Caching
	cacheMu sync.Mutex
	cache   *MetricPoint
	cacheAt time.Time

	// VM Info Caching
	vmInfoMu sync.Mutex
	vmInfo   *VMInfo
	vmInfoAt time.Time

	// Metrics Descriptors
	upDesc             *prometheus.Desc
	scrapeDuration     prometheus.Gauge
	scrapeDurationDesc *prometheus.Desc

	// API Observability
	apiStatusCode         *prometheus.Desc
	apiRequestsTotal      *prometheus.CounterVec
	apiRequestsTotalDesc  *prometheus.Desc // For Describe
	
	// Exporter Meta
	buildInfoDesc *prometheus.Desc
	infoDesc *prometheus.Desc

	cpuUsageDesc     *prometheus.Desc
	memUsedDesc      *prometheus.Desc
	memTotalDesc     *prometheus.Desc
	diskUsedDesc     *prometheus.Desc
	diskTotalDesc    *prometheus.Desc
	netRecvBytesDesc *prometheus.Desc
	netSendBytesDesc *prometheus.Desc
	uptimeDesc       *prometheus.Desc
}

func NewHostingerCollector(cfg Config) *HostingerCollector {
	labels := []string{"vps_id", "hostname"}

	scrapeDuration := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "hostinger_vps_scrape_duration_seconds",
		Help: "Duration of the last Hostinger API call in seconds.",
	})

	apiRequestsTotal := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "hostinger_vps_api_requests_total",
		Help: "Total number of Hostinger API requests by status code.",
	}, []string{"status_code", "endpoint"})

	return &HostingerCollector{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
		scrapeDuration:     scrapeDuration,
		scrapeDurationDesc: scrapeDuration.Desc(),
		apiRequestsTotal:   apiRequestsTotal,
		apiRequestsTotalDesc: apiRequestsTotal.WithLabelValues("200", "metrics").Desc(), // Approximate for Describe

		apiStatusCode: prometheus.NewDesc(
			"hostinger_vps_api_last_status_code",
			"The HTTP status code of the last Hostinger API call.",
			[]string{"endpoint"}, nil,
		),
		buildInfoDesc: prometheus.NewDesc(
			"hostinger_vps_exporter_build_info",
			"A metric with a constant '1' value labeled by version, revision, etc.",
			[]string{"version", "go_version", "revision"}, nil,
		),

		upDesc: prometheus.NewDesc(
			"hostinger_vps_exporter_up",
			"Whether the last scrape of Hostinger VPS metrics was successful (1) or not (0).",
			labels, nil,
		),
		infoDesc: prometheus.NewDesc(
			"hostinger_vps_info",
			"Static information about the VPS (plan, os, etc.).",
			[]string{"vps_id", "hostname", "plan", "os", "ip"}, nil,
		),
		cpuUsageDesc: prometheus.NewDesc(
			"hostinger_vps_cpu_usage_ratio",
			"CPU usage as a ratio (0-1) reported by Hostinger API.",
			labels, nil,
		),
		memUsedDesc: prometheus.NewDesc(
			"hostinger_vps_memory_used_bytes",
			"Memory used in bytes reported by Hostinger API.",
			labels, nil,
		),
		memTotalDesc: prometheus.NewDesc(
			"hostinger_vps_memory_total_bytes",
			"Total memory in bytes reported by Hostinger API.",
			labels, nil,
		),
		diskUsedDesc: prometheus.NewDesc(
			"hostinger_vps_disk_used_bytes",
			"Disk used in bytes reported by Hostinger API.",
			labels, nil,
		),
		diskTotalDesc: prometheus.NewDesc(
			"hostinger_vps_disk_total_bytes",
			"Total disk size in bytes reported by Hostinger API.",
			labels, nil,
		),
		netRecvBytesDesc: prometheus.NewDesc(
			"hostinger_vps_network_receive_bytes_last30m",
			"Network receive bytes reported by Hostinger API (value in last 30m window).",
			labels, nil,
		),
		netSendBytesDesc: prometheus.NewDesc(
			"hostinger_vps_network_transmit_bytes_last30m",
			"Network transmit bytes reported by Hostinger API (value in last 30m window).",
			labels, nil,
		),
		uptimeDesc: prometheus.NewDesc(
			"hostinger_vps_uptime_seconds",
			"Uptime in seconds reported by Hostinger API.",
			labels, nil,
		),
	}
}

func (c *HostingerCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.upDesc
	ch <- c.scrapeDurationDesc
	ch <- c.apiStatusCode
	c.apiRequestsTotal.Describe(ch)
	ch <- c.buildInfoDesc
	ch <- c.infoDesc
	ch <- c.cpuUsageDesc
	ch <- c.memUsedDesc
	ch <- c.memTotalDesc
	ch <- c.diskUsedDesc
	ch <- c.diskTotalDesc
	ch <- c.netRecvBytesDesc
	ch <- c.netSendBytesDesc
	ch <- c.uptimeDesc
}

func (c *HostingerCollector) Collect(ch chan<- prometheus.Metric) {
	// Fetch static VM info (Totals & Hostname)
	// We fetch this first to get the hostname for labels
	vmInfo, err := c.getVMInfo()
	hostname := "unknown"
	if err == nil && vmInfo != nil {
		hostname = vmInfo.Hostname
	} else {
		log.Printf("warning: failed to fetch VM info: %v", err)
	}

	lbls := []string{c.cfg.VMID, hostname}

	// Fetch dynamic metrics
	lastStatusCode := 0
	point, err := c.getMetrics(&lastStatusCode)
	
	// Emit API status code (metrics endpoint)
	ch <- prometheus.MustNewConstMetric(
		c.apiStatusCode,
		prometheus.GaugeValue,
		float64(lastStatusCode),
		"/virtual-machines/{id}/metrics",
	)

	// Emit accumulated API request counters
	c.apiRequestsTotal.Collect(ch)

	if err != nil {
		log.Printf("error scraping Hostinger metrics: %v", err)
		ch <- prometheus.MustNewConstMetric(
			c.upDesc,
			prometheus.GaugeValue,
			0,
			lbls...,
		)
		// Emit scrape duration (updated during fetch, even if failed)
		ch <- c.scrapeDuration
		return
	}

	if point == nil {
		log.Printf("no metrics returned for VM %s", c.cfg.VMID)
		ch <- prometheus.MustNewConstMetric(
			c.upDesc,
			prometheus.GaugeValue,
			0,
			lbls...,
		)
		ch <- c.scrapeDuration
		return
	}

	// Mark exporter as up
	ch <- prometheus.MustNewConstMetric(
		c.upDesc,
		prometheus.GaugeValue,
		1,
		lbls...,
	)

	if vmInfo != nil {
		ch <- prometheus.MustNewConstMetric(
			c.memTotalDesc,
			prometheus.GaugeValue,
			float64(vmInfo.Memory)*1024*1024, // MB -> Bytes
			lbls...,
		)
		ch <- prometheus.MustNewConstMetric(
			c.diskTotalDesc,
			prometheus.GaugeValue,
			float64(vmInfo.Disk)*1024*1024, // MB -> Bytes
			lbls...,
		)

		// Info Metric
		// "vps_id", "hostname", "plan", "os", "ip"
		ch <- prometheus.MustNewConstMetric(
			c.infoDesc,
			prometheus.GaugeValue,
			1,
			c.cfg.VMID, hostname, vmInfo.Plan, vmInfo.OS, vmInfo.IP,
		)
	}

	// CPU ratio (0-1)
	cpuRatio := point.CPUPercent / 100.0
	ch <- prometheus.MustNewConstMetric(
		c.cpuUsageDesc,
		prometheus.GaugeValue,
		cpuRatio,
		lbls...,
	)

	ch <- prometheus.MustNewConstMetric(
		c.memUsedDesc,
		prometheus.GaugeValue,
		point.MemUsedBytes,
		lbls...,
	)

	ch <- prometheus.MustNewConstMetric(
		c.diskUsedDesc,
		prometheus.GaugeValue,
		point.DiskUsedBytes,
		lbls...,
	)

	// Network bytes (Gauge, representing usage in the last window)
	ch <- prometheus.MustNewConstMetric(
		c.netRecvBytesDesc,
		prometheus.GaugeValue,
		point.NetReceiveBytes,
		lbls...,
	)

	ch <- prometheus.MustNewConstMetric(
		c.netSendBytesDesc,
		prometheus.GaugeValue,
		point.NetTransmitBytes,
		lbls...,
	)

	ch <- prometheus.MustNewConstMetric(
		c.uptimeDesc,
		prometheus.GaugeValue,
		point.UptimeSeconds,
		lbls...,
	)

	// Emit scrape duration (updated during fetch)
	ch <- c.scrapeDuration

	// Emit build info
	// TODO: inject these via ldflags
	ch <- prometheus.MustNewConstMetric(
		c.buildInfoDesc,
		prometheus.GaugeValue,
		1,
		"0.1.0", "go1.21", "HEAD",
	)
}
