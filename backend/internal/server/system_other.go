//go:build !darwin && !linux

package server

func collectGPUs() []systemGPU { return nil }
