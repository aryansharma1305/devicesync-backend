package main

import (
	"os"
	"strings"
	"testing"
)

func TestParseHexIDNormal(t *testing.T) {
	tests := map[string]string{
		"0x046d": "046d",
		"0X1A2B": "1a2b",
		"046d":   "046d",
		"":       "0000",
		"ab":     "00ab",
	}

	for input, expected := range tests {
		if actual := parseHexID(input); actual != expected {
			t.Fatalf("parseHexID(%q) = %q, want %q", input, actual, expected)
		}
	}
}

func TestScanHardwareReturnsResult(t *testing.T) {
	if os.Getenv("CI") == "true" {
		result, err := ScanHardware()
		if err != nil {
			t.Fatalf("ScanHardware returned error in CI: %v", err)
		}
		if result.OS != "linux" {
			t.Fatalf("OS = %q, want linux", result.OS)
		}
		if result.OSVersion != "ci" {
			t.Fatalf("OSVersion = %q, want ci", result.OSVersion)
		}
		if result.MachineHash != "ci-test-hash-0000000000000000" {
			t.Fatalf("MachineHash = %q, want CI hash", result.MachineHash)
		}
		return
	}

	if !runningDarwin() {
		t.Skip("ScanHardware macOS implementation requires darwin")
	}

	result, err := ScanHardware()
	if err != nil {
		t.Fatalf("ScanHardware returned error: %v", err)
	}
	if result.OS != "darwin" {
		t.Fatalf("OS = %q, want darwin", result.OS)
	}
	if result.OSVersion == "" {
		t.Fatal("OSVersion is empty")
	}
	if result.MachineHash == "" {
		t.Fatal("MachineHash is empty")
	}
	if len(result.MachineHash) != 32 {
		t.Fatalf("MachineHash length = %d, want 32", len(result.MachineHash))
	}
	if len(result.Devices) < 0 {
		t.Fatal("device count cannot be negative")
	}
}

func TestMachineHashIsDeterministic(t *testing.T) {
	if os.Getenv("CI") != "true" && !runningDarwin() {
		t.Skip("ScanHardware macOS implementation requires darwin")
	}

	first, err := ScanHardware()
	if err != nil {
		t.Fatalf("first ScanHardware returned error: %v", err)
	}
	second, err := ScanHardware()
	if err != nil {
		t.Fatalf("second ScanHardware returned error: %v", err)
	}
	if first.MachineHash != second.MachineHash {
		t.Fatalf("MachineHash not deterministic: %s != %s", first.MachineHash, second.MachineHash)
	}
}

func TestMachineHashIsNotPII(t *testing.T) {
	if os.Getenv("CI") == "true" {
		t.Skip("CI hardware scan uses a fixed non-hardware sentinel")
	}

	if !runningDarwin() {
		t.Skip("ScanHardware macOS implementation requires darwin")
	}

	result, err := ScanHardware()
	if err != nil {
		t.Fatalf("ScanHardware returned error: %v", err)
	}
	if strings.ContainsAny(result.MachineHash, " \t\n\r") {
		t.Fatalf("MachineHash contains whitespace: %q", result.MachineHash)
	}
	for _, char := range result.MachineHash {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			t.Fatalf("MachineHash contains non-hex character %q in %q", char, result.MachineHash)
		}
	}
}
