package report

import (
	"time"
)

const Schema = 2

type Report struct {
	Schema  int            `json:"schema"`
	Version string         `json:"version"`
	Profile string         `json:"profile"`
	At      time.Time      `json:"created_at"`
	System  System         `json:"system"`
	Metrics []Metric       `json:"metrics"`
	Network []NetworkPoint `json:"network,omitempty"`
}

type NetworkPoint struct {
	Method   string   `json:"method,omitempty"`
	Server   string   `json:"server"`
	Location string   `json:"location,omitempty"`
	Download *float64 `json:"download_bps,omitempty"`
	Upload   *float64 `json:"upload_bps,omitempty"`
	Latency  *float64 `json:"latency_ms,omitempty"`
	Error    string   `json:"error,omitempty"`
}

type System struct {
	CPUModel       string  `json:"cpu_model,omitempty"`
	Frequency      float64 `json:"frequency_mhz,omitempty"`
	SwapTotal      uint64  `json:"swap_total_bytes,omitempty"`
	SwapFree       *uint64 `json:"swap_free_bytes,omitempty"`
	DiskTotal      uint64  `json:"disk_total_bytes,omitempty"`
	DiskAvailable  *uint64 `json:"disk_available_bytes,omitempty"`
	Uptime         uint64  `json:"uptime_seconds,omitempty"`
	LoadAverage    string  `json:"load_average,omitempty"`
	Provider       string  `json:"provider,omitempty"`
	Location       string  `json:"location,omitempty"`
	OS             string  `json:"os"`
	Arch           string  `json:"arch"`
	Kernel         string  `json:"kernel"`
	Virtualization string  `json:"virtualization,omitempty"`
	CPUs           int     `json:"logical_cpus"`
	Workers        int     `json:"workers"`
	Memory         uint64  `json:"memory_bytes"`
	Available      uint64  `json:"available_bytes"`
}

type Metric struct {
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Method string  `json:"method,omitempty"`
	Error  string  `json:"error,omitempty"`
}
