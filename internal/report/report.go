package report

import (
	"time"
)

const Schema = 2

type Report struct {
	Schema  int       `json:"schema"`
	Version string    `json:"version"`
	Profile string    `json:"profile"`
	At      time.Time `json:"created_at"`
	System  System    `json:"system"`
	Metrics []Metric  `json:"metrics"`
}

type System struct {
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	Kernel         string `json:"kernel"`
	Virtualization string `json:"virtualization,omitempty"`
	CPUs           int    `json:"logical_cpus"`
	Workers        int    `json:"workers"`
	Memory         uint64 `json:"memory_bytes"`
	Available      uint64 `json:"available_bytes"`
}

type Metric struct {
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Unit   string  `json:"unit"`
	Method string  `json:"method,omitempty"`
	Error  string  `json:"error,omitempty"`
}
