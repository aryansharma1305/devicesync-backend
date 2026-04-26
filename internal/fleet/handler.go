package fleet

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

func ListDevicesHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := orgIDFromContext(c)
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing organization context")
			return
		}

		limit, err := parseLimit(c.Query("limit"))
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", "limit must be a number")
			return
		}

		rows, nextCursor, err := svc.ListDevices(c.Request.Context(), orgID, c.Query("after"), limit, c.Query("status"))
		if err != nil {
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list devices")
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"data":        rows,
			"next_cursor": nullableCursor(nextCursor),
			"total":       len(rows),
		})
	}
}

func GetSummaryHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := orgIDFromContext(c)
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing organization context")
			return
		}

		row, err := svc.GetSummary(c.Request.Context(), orgID)
		if err != nil {
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to get fleet summary")
			return
		}

		c.JSON(http.StatusOK, row)
	}
}

func ListMachinesHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := orgIDFromContext(c)
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing organization context")
			return
		}

		limit, err := parseLimit(c.Query("limit"))
		if err != nil {
			writeError(c, http.StatusBadRequest, "INVALID_PAYLOAD", "limit must be a number")
			return
		}

		rows, nextCursor, err := svc.ListMachines(c.Request.Context(), orgID, c.Query("after"), limit)
		if err != nil {
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to list machines")
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"data":        rows,
			"next_cursor": nullableCursor(nextCursor),
		})
	}
}

func GetMachineHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := orgIDFromContext(c)
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing organization context")
			return
		}

		row, err := svc.GetMachine(c.Request.Context(), orgID, c.Param("id"))
		if err != nil {
			var serviceErr *ServiceError
			if errors.As(err, &serviceErr) && serviceErr.Code == "MACHINE_NOT_FOUND" {
				writeError(c, http.StatusNotFound, serviceErr.Code, serviceErr.Message)
				return
			}
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Failed to get machine")
			return
		}

		c.JSON(http.StatusOK, row)
	}
}

func parseLimit(raw string) (int, error) {
	if raw == "" {
		return 20, nil
	}
	limit, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	return normalizeLimit(limit), nil
}

func nullableCursor(cursor string) *string {
	if cursor == "" {
		return nil
	}
	return &cursor
}

func orgIDFromContext(c *gin.Context) (string, bool) {
	value, exists := c.Get("org_id")
	if !exists {
		return "", false
	}
	orgID, ok := value.(string)
	if !ok || orgID == "" {
		return "", false
	}
	return orgID, true
}

func writeError(c *gin.Context, statusCode int, code string, message string) {
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}
