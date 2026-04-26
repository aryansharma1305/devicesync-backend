package main

import (
	"context"
	"fmt"
	"log"
	"time"
)

type Agent struct {
	client       *Client
	pollInterval time.Duration
}

func New(client *Client, pollInterval time.Duration) *Agent {
	return &Agent{
		client:       client,
		pollInterval: pollInterval,
	}
}

func (a *Agent) Run(ctx context.Context) error {
	if err := a.runOnce(ctx); err != nil {
		return err
	}

	ticker := time.NewTicker(a.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := a.runOnce(ctx); err != nil {
				return err
			}
		}
	}
}

func (a *Agent) runOnce(ctx context.Context) error {
	scan, err := ScanHardware()
	if err != nil {
		log.Printf("[DeviceSync] scan failed: %v", err)
		return err
	}

	fmt.Printf("[DeviceSync] Scanned %d devices on %s %s\n", len(scan.Devices), scan.OS, scan.OSVersion)

	response, err := a.client.PostScan(ctx, scan)
	if err != nil {
		log.Printf("[DeviceSync] post scan failed: %v", err)
		return nil
	}

	for _, result := range response.Results {
		fmt.Printf("  [%s] %s:%s -> risk=%s score=%.2f driver=%s\n",
			result.RiskLevel, result.VendorID, result.DeviceID,
			result.RiskLevel, result.AvgScore, result.RecommendedDriver)
		if result.RiskLevel == "high" {
			info, err := a.client.GetDriverInfo(ctx, result.VendorID, result.DeviceID)
			if err != nil {
				log.Printf("[DeviceSync] get driver info for %s:%s failed: %v", result.VendorID, result.DeviceID, err)
				continue
			}
			fmt.Printf("  HIGH RISK: %s:%s - recommended driver: %s\n",
				result.VendorID, result.DeviceID, info.RecommendedDriver)
		}
	}

	if response.MachineID != "" {
		fmt.Printf("[DeviceSync] Machine registered as %s\n", response.MachineID)
	}

	return nil
}
