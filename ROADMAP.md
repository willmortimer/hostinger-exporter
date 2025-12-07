# Roadmap

This document outlines the future development plans for the Hostinger VPS Exporter.

## Short Term

- [x] **Production Release Workflow:** Automated binary releases for Linux/macOS (amd64/arm64).
- [x] **Dashboard Improvements:** Metadata tables (Plan, OS) and Status History.
- [ ] **Structured Logging:** Migrate from `std/log` to `log/slog` for JSON logging support.

## Medium Term

- **Configuration File:**
  - Transition from pure Environment Variables to `config.yaml`.
  - Support defining multiple VPS instances in a single config.

- **Auto-Discovery:**
  - Implement logic to query `GET /virtual-machines` to automatically discover all available VPS IDs.
  - Automatically monitor all discovered VMs without manual ID configuration.

- **Extended Metrics:**
  - Add support for **IP Address** monitoring (requires handling nested JSON in API).
  - Add support for **Backup Status** metrics.

## Long Term

- **Helm Chart:** Create a Helm chart for easy Kubernetes deployment.
- **Official Grafana Marketplace Dashboard:** Publish the dashboard to Grafana's official registry.

