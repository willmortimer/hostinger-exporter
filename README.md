# Hostinger VPS Prometheus Exporter

[![Go Report Card](https://goreportcard.com/badge/github.com/willmortimer/hostinger-exporter)](https://goreportcard.com/report/github.com/willmortimer/hostinger-exporter)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

A Prometheus exporter for Hostinger VPS metrics, scraping the Hostinger API (`/api/vps/v1/virtual-machines/{id}/metrics`). It exposes CPU, memory, disk, network, and uptime metrics.

This exporter complements system-level exporters (like `node_exporter`) by providing the "provider's view" of your VPS, which is useful for cross-referencing resource usage as reported by the hypervisor.

See [ROADMAP.md](ROADMAP.md) for future plans.

## Usage

### Prerequisites

- A Hostinger API Token (read-only recommended if available).
- The VPS ID (from hPanel or API).

### Quick Start (Docker Compose)

1.  Generate your local config:
    ```bash
    mise run setup-env
    ```
2.  Edit `.env` and fill in `HOSTINGER_API_TOKEN` and `HOSTINGER_VM_ID`.
3.  Start the stack:
    ```bash
    mise run dev
    # or: docker compose -f compose.dev.yaml up --build
    ```
    - **Exporter**: http://localhost:9100/metrics
    - **Prometheus**: http://localhost:9090
    - **Grafana**: http://localhost:3000 (admin/admin)

### Local Development

This project uses `mise` for tool management.

1.  Install tools:
    ```bash
    mise install
    ```
2.  Run locally:
    ```bash
    export HOSTINGER_API_TOKEN=...
    export HOSTINGER_VM_ID=...
    mise run run-local
    ```
3.  Run tests:
    ```bash
    mise run test
    ```

### Pre-commit Hooks

For contributors, we use `pre-commit` to ensure code quality:

```bash
pip install pre-commit
pre-commit install
```

## Configuration

| Environment Variable | Description | Default |
| -------------------- | ----------- | ------- |
| `HOSTINGER_API_TOKEN` | **Required.** Your Hostinger API Token. | - |
| `HOSTINGER_VM_ID` | **Required.** The ID of the VPS to monitor. | - |
| `HOSTINGER_BASE_URL` | Base URL for Hostinger API. | `https://developers.hostinger.com` |
| `EXPORTER_PORT` | Port to listen on. | `9100` |
| `POLL_INTERVAL_SECONDS` | Cache TTL in seconds. Data is cached for this duration. | `30` |
| `TIME_WINDOW_SECONDS` | Time window for metric query (e.g. last 30 mins). | `1800` |

## Metrics

All metrics are prefixed with `hostinger_vps_`.

| Metric Name | Type | Description |
| ----------- | ---- | ----------- |
| `exporter_up` | Gauge | 1 if the last scrape was successful, 0 otherwise. |
| `scrape_duration_seconds` | Gauge | Duration of the last Hostinger API call in seconds. |
| `info` | Gauge | Static info (Plan, OS, etc.) with value 1. |
| `cpu_usage_ratio` | Gauge | CPU usage ratio (0.0 - 1.0). |
| `memory_used_bytes` | Gauge | Memory used in bytes. |
| `memory_total_bytes` | Gauge | Total memory in bytes. |
| `disk_used_bytes` | Gauge | Disk used in bytes. |
| `disk_total_bytes` | Gauge | Total disk in bytes. |
| `network_receive_bytes` | Gauge | Network bytes received (in last window). |
| `network_transmit_bytes` | Gauge | Network bytes transmitted (in last window). |
| `uptime_seconds` | Gauge | Uptime in seconds. |

## Alerting

A sample alert configuration is provided in [`alerts/hostinger_rules.yml`](alerts/hostinger_rules.yml). It includes rules for:
- `HostingerVPSDown`: Exporter failed to fetch metrics.
- `HostingerVPSHighCPU`: CPU usage > 90% for 15m.
- `HostingerVPSHighMemory`: Memory usage > 90% for 15m.
- `HostingerVPSHighDisk`: Disk usage > 90% for 1h.

## Security

This exporter requires an API token. **Do not commit your `.env` file.**
The exporter is read-only and does not modify your VPS state.

## Dashboard

Import `grafana/dashboards/hostinger-vps-overview.json` into Grafana to get a pre-configured overview.

If you want to install this dashboard via Grafana ID (once published), upload the JSON to [grafana.com/dashboards](https://grafana.com/dashboards) and get a numeric ID.
