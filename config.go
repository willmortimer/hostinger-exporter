package main

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	APIToken   string
	BaseURL    string
	VMID       string
	Port       string
	CacheTTL   time.Duration
	TimeWindow time.Duration
}

func loadConfig() Config {
	token := os.Getenv("HOSTINGER_API_TOKEN")
	vmID := os.Getenv("HOSTINGER_VM_ID")
	baseURL := os.Getenv("HOSTINGER_BASE_URL")
	port := os.Getenv("EXPORTER_PORT")
	poll := os.Getenv("POLL_INTERVAL_SECONDS")
	window := os.Getenv("TIME_WINDOW_SECONDS")

	if baseURL == "" {
		baseURL = "https://developers.hostinger.com/api/vps/v1"
	} else {
		// Ensure /api/vps/v1 is present or appended if the user just gave the domain
		// But the user example showed HOSTINGER_BASE_URL="https://developers.hostinger.com"
		// and the code did `baseURL + "/api/vps/v1"`.
		// I will check for suffix to be safe, or just follow the example strictly.
		// The example code used:
		// BaseURL:    baseURL + "/api/vps/v1",
		if !strings.Contains(baseURL, "/api/vps/v1") {
			baseURL = strings.TrimRight(baseURL, "/") + "/api/vps/v1"
		}
	}

	if port == "" {
		port = "9100"
	}

	if token == "" || vmID == "" {
		// In dev/test we might want to skip this check or mock it, but for main app it's fatal.
		// We'll let main() decide if it wants to log.Fatal, but here we can just log and exit or return empty.
		// The original code did log.Fatal.
		log.Fatal("HOSTINGER_API_TOKEN and HOSTINGER_VM_ID must be set")
	}

	// Default 30s as per mise.toml, serves as Cache TTL
	cacheTTL := 30 * time.Second
	if poll != "" {
		if v, err := strconv.Atoi(poll); err == nil && v > 0 {
			cacheTTL = time.Duration(v) * time.Second
		}
	}

	windowDur := 2 * time.Minute
	if window != "" {
		if v, err := strconv.Atoi(window); err == nil && v > 0 {
			windowDur = time.Duration(v) * time.Second
		}
	}

	return Config{
		APIToken:   token,
		BaseURL:    baseURL,
		VMID:       vmID,
		Port:       port,
		CacheTTL:   cacheTTL,
		TimeWindow: windowDur,
	}
}

