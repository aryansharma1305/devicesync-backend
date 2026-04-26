package scan

import (
	"net/http"

	"devicesync/internal/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type ScanRequest struct {
	MachineHash string               `json:"machine_hash"`
	OS          string               `json:"os"`
	OSVersion   string               `json:"os_version"`
	Devices     []models.DeviceInput `json:"devices"`
}

func Handler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		var request ScanRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", "Invalid scan payload")
			return
		}

		if message := validateScanRequest(request); message != "" {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", message)
			return
		}

		orgID, ok := orgIDFromContext(c)
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing organization context")
			return
		}

		ctx := c.Request.Context()
		machineID, err := svc.UpsertMachine(ctx, orgID, request.MachineHash, request.OS, request.OSVersion)
		if err != nil {
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to upsert machine")
			return
		}

		if err := svc.UpsertDevices(ctx, machineID, request.Devices); err != nil {
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to upsert devices")
			return
		}

		results := make([]models.CompatResult, 0, len(request.Devices))
		for index := range request.Devices {
			device := request.Devices[index]
			result, err := svc.LookupCompat(ctx, device.VendorID, device.DeviceID, request.OSVersion)
			if err != nil {
				writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to look up compatibility")
				return
			}
			results = append(results, result)
		}

		c.JSON(http.StatusOK, gin.H{
			"machine_id": machineID,
			"results":    results,
		})
	}
}

func validateScanRequest(request ScanRequest) string {
	if request.MachineHash == "" {
		return "machine_hash is required"
	}
	if request.OS == "" {
		return "os is required"
	}
	if request.OS != "windows" && request.OS != "linux" && request.OS != "darwin" {
		return "os must be one of windows, linux, darwin"
	}
	if request.OSVersion == "" {
		return "os_version is required"
	}
	if len(request.Devices) == 0 {
		return "devices must not be empty"
	}
	for index := range request.Devices {
		device := request.Devices[index]
		if device.VendorID == "" || device.DeviceID == "" || device.Class == "" {
			return "each device must include vendor_id, device_id, and class"
		}
	}
	return ""
}

func orgIDFromContext(c *gin.Context) (string, bool) {
	value, exists := c.Get("org_id")
	if !exists {
		return "", false
	}

	switch typed := value.(type) {
	case uuid.UUID:
		return typed.String(), true
	case string:
		if typed == "" {
			return "", false
		}
		return typed, true
	default:
		return "", false
	}
}

func writeError(c *gin.Context, statusCode int, code string, message string) {
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}
