package driver

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

func Handler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		vendorID := c.Param("vendor_id")
		deviceID := c.Param("device_id")
		if vendorID == "" || deviceID == "" {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", "vendor_id and device_id are required")
			return
		}

		info, err := svc.GetDriver(c.Request.Context(), vendorID, deviceID)
		if err != nil {
			var serviceErr *ServiceError
			if errors.As(err, &serviceErr) && serviceErr.Code == "DEVICE_NOT_FOUND" {
				writeError(c, http.StatusNotFound, serviceErr.Code, serviceErr.Message)
				return
			}

			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to fetch driver")
			return
		}

		c.JSON(http.StatusOK, info)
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
