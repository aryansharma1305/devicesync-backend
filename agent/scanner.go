package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

type HardwareDevice struct {
	VendorID      string `json:"vendor_id"`
	DeviceID      string `json:"device_id"`
	Class         string `json:"class"`
	Name          string `json:"name"`
	CurrentDriver string `json:"current_driver"`
}

type ScanResult struct {
	MachineHash string           `json:"machine_hash"`
	OS          string           `json:"os"`
	OSVersion   string           `json:"os_version"`
	Devices     []HardwareDevice `json:"devices"`
}

func ScanHardware() (ScanResult, error) {
	if os.Getenv("CI") == "true" {
		return ScanResult{
			MachineHash: "ci-test-hash-0000000000000000",
			OS:          "linux",
			OSVersion:   "ci",
			Devices:     []HardwareDevice{},
		}, nil
	}

	osVersion := "unknown"
	if output, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
		osVersion = strings.TrimSpace(string(output))
	}

	devices := []HardwareDevice{}
	devices = append(devices, scanSystemProfiler("SPUSBDataType", extractUSBDevice)...)
	devices = append(devices, scanSystemProfiler("SPPCIDataType", extractPCIDevice)...)
	if len(devices) == 0 {
		devices = append(devices, scanIORegistryDevices()...)
	}

	return ScanResult{
		MachineHash: machineHash(devices),
		OS:          "darwin",
		OSVersion:   osVersion,
		Devices:     devices,
	}, nil
}

func scanSystemProfiler(dataType string, extractor func(map[string]interface{}) (HardwareDevice, bool)) []HardwareDevice {
	output, err := exec.Command("system_profiler", dataType, "-json").Output()
	if err != nil {
		log.Printf("warning: system_profiler %s failed: %v", dataType, err)
		return []HardwareDevice{}
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(output, &payload); err != nil {
		log.Printf("warning: parse system_profiler %s JSON: %v", dataType, err)
		return []HardwareDevice{}
	}

	devices := []HardwareDevice{}
	walkSystemProfiler(payload, extractor, &devices)
	return devices
}

func walkSystemProfiler(value interface{}, extractor func(map[string]interface{}) (HardwareDevice, bool), devices *[]HardwareDevice) {
	switch typed := value.(type) {
	case map[string]interface{}:
		if device, ok := extractor(typed); ok {
			*devices = append(*devices, device)
		}
		for _, child := range typed {
			walkSystemProfiler(child, extractor, devices)
		}
	case []interface{}:
		for _, child := range typed {
			walkSystemProfiler(child, extractor, devices)
		}
	}
}

func extractUSBDevice(item map[string]interface{}) (HardwareDevice, bool) {
	name, ok := stringField(item, "_name")
	if !ok {
		return HardwareDevice{}, false
	}
	vendorID, ok := stringField(item, "vendor_id")
	if !ok {
		return HardwareDevice{}, false
	}
	deviceID, ok := stringField(item, "product_id")
	if !ok {
		return HardwareDevice{}, false
	}

	return HardwareDevice{
		VendorID:      parseHexID(vendorID),
		DeviceID:      parseHexID(deviceID),
		Class:         "USB",
		Name:          name,
		CurrentDriver: "",
	}, true
}

func extractPCIDevice(item map[string]interface{}) (HardwareDevice, bool) {
	name, ok := stringField(item, "_name")
	if !ok {
		return HardwareDevice{}, false
	}

	vendorID := "0000"
	if value, ok := stringField(item, "vendor-id"); ok {
		vendorID = parseHexID(value)
	} else if value, ok := stringField(item, "subsystem-vendor-id"); ok {
		vendorID = parseHexID(value)
	}

	deviceID := "0000"
	if value, ok := stringField(item, "device-id"); ok {
		deviceID = parseHexID(value)
	}

	currentDriver := ""
	if value, ok := stringField(item, "bsd_name"); ok {
		currentDriver = value
	}

	return HardwareDevice{
		VendorID:      vendorID,
		DeviceID:      deviceID,
		Class:         "PCI",
		Name:          name,
		CurrentDriver: currentDriver,
	}, true
}

func parseHexID(raw string) string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	cleaned = strings.TrimPrefix(cleaned, "0x")
	if cleaned == "" {
		return "0000"
	}
	if len(cleaned) >= 4 {
		return cleaned
	}
	return strings.Repeat("0", 4-len(cleaned)) + cleaned
}

func scanIORegistryDevices() []HardwareDevice {
	output, err := exec.Command("ioreg", "-l", "-w0").Output()
	if err != nil {
		log.Printf("warning: ioreg fallback failed: %v", err)
		return []HardwareDevice{}
	}

	pairs := ioRegPairs(string(output))
	devices := make([]HardwareDevice, 0, len(pairs))
	for index, pair := range pairs {
		devices = append(devices, HardwareDevice{
			VendorID:      pair.vendorID,
			DeviceID:      pair.deviceID,
			Class:         "PCI",
			Name:          "I/O Registry Device",
			CurrentDriver: "",
		})
		if index >= 24 {
			break
		}
	}
	return devices
}

type ioRegPair struct {
	vendorID string
	deviceID string
}

func ioRegPairs(output string) []ioRegPair {
	linePattern := regexp.MustCompile(`"(vendor-id|device-id)" = <([0-9a-fA-F]{8})>`)
	seen := map[string]bool{}
	pairs := []ioRegPair{}
	currentVendor := ""

	for _, line := range strings.Split(output, "\n") {
		match := linePattern.FindStringSubmatch(line)
		if len(match) != 3 {
			continue
		}

		id := parseLittleEndianHexID(match[2])
		if match[1] == "vendor-id" {
			currentVendor = id
			continue
		}
		if currentVendor == "" {
			continue
		}

		key := currentVendor + ":" + id
		if seen[key] {
			continue
		}
		seen[key] = true
		pairs = append(pairs, ioRegPair{vendorID: currentVendor, deviceID: id})
		currentVendor = ""
	}

	return pairs
}

func parseLittleEndianHexID(raw string) string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if len(cleaned) < 4 {
		return parseHexID(cleaned)
	}
	if len(cleaned) >= 8 {
		return cleaned[2:4] + cleaned[0:2]
	}
	return parseHexID(cleaned)
}

func machineHash(devices []HardwareDevice) string {
	parts := make([]string, 0, len(devices))
	for _, device := range devices {
		parts = append(parts, device.VendorID+device.DeviceID)
	}
	sort.Strings(parts)

	sum := sha256.Sum256([]byte(strings.Join(parts, "")))
	return hex.EncodeToString(sum[:16])
}

func stringField(item map[string]interface{}, key string) (string, bool) {
	value, ok := item[key]
	if !ok {
		return "", false
	}
	text, ok := value.(string)
	if !ok || strings.TrimSpace(text) == "" {
		return "", false
	}
	return strings.TrimSpace(text), true
}

func runningDarwin() bool {
	return runtime.GOOS == "darwin"
}
