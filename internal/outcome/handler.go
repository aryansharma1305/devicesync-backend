package outcome

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

type OutcomePayload struct {
	MachineID     string `json:"machine_id"`
	VendorID      string `json:"vendor_id"`
	DeviceID      string `json:"device_id"`
	DriverVersion string `json:"driver_version"`
	OSVersion     string `json:"os_version"`
	Result        string `json:"result"`
	ErrorCode     string `json:"error_code"`
}

func Handler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		var payload OutcomePayload
		if err := c.ShouldBindJSON(&payload); err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", "Invalid outcome payload")
			return
		}

		if message := validatePayloadShape(payload); message != "" {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", message)
			return
		}

		if err := svc.Validate(c.Request.Context(), payload); err != nil {
			var serviceErr *ServiceError
			if errors.As(err, &serviceErr) {
				statusCode := http.StatusUnprocessableEntity
				if serviceErr.Code == "INVALID_PAYLOAD" {
					statusCode = http.StatusBadRequest
				}
				writeError(c, statusCode, serviceErr.Code, serviceErr.Message)
				return
			}
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to validate outcome")
			return
		}

		if err := svc.Persist(c.Request.Context(), payload); err != nil {
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to persist outcome")
			return
		}

		c.Status(http.StatusNoContent)

		go func() {
			if err := svc.RecalcCompatScore(context.Background(), payload.VendorID, payload.DeviceID, payload.OSVersion); err != nil {
				logBackgroundError("recalculate compatibility score", err)
			}
		}()
		go func() {
			if err := svc.InvalidateCache(context.Background(), payload.VendorID, payload.DeviceID, payload.OSVersion); err != nil {
				logBackgroundError("invalidate compatibility cache", err)
			}
		}()
		go func() {
			if err := svc.MaybeEnqueueRetrain(context.Background()); err != nil {
				logBackgroundError("maybe enqueue retrain", err)
			}
		}()
	}
}

func validatePayloadShape(payload OutcomePayload) string {
	if payload.MachineID == "" {
		return "machine_id is required"
	}
	if payload.VendorID == "" {
		return "vendor_id is required"
	}
	if payload.DeviceID == "" {
		return "device_id is required"
	}
	if payload.DriverVersion == "" {
		return "driver_version is required"
	}
	if payload.OSVersion == "" {
		return "os_version is required"
	}
	if !validResult(payload.Result) {
		return "result must be one of success, failure, partial"
	}
	return ""
}

func writeError(c *gin.Context, statusCode int, code string, message string) {
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}

func logBackgroundError(action string, err error) {
	log.Printf("%s: %v", action, err)
}
