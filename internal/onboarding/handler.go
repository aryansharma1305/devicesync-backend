package onboarding

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type registerRequest struct {
	OrgName  string `json:"org_name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type createAPIKeyRequest struct {
	Name string `json:"name"`
}

func RegisterHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req registerRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			writeError(c, http.StatusBadRequest, CodeInvalidPayload, "Invalid payload")
			return
		}

		result, err := svc.RegisterOrg(c.Request.Context(), req.OrgName, req.Email, req.Password)
		if err != nil {
			switch ErrorCode(err) {
			case CodeEmailTaken:
				writeError(c, http.StatusConflict, CodeEmailTaken, err.Error())
			case CodeInvalidPayload:
				writeError(c, http.StatusBadRequest, CodeInvalidPayload, err.Error())
			default:
				writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected server error")
			}
			return
		}

		c.JSON(http.StatusCreated, result)
	}
}

func LoginHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req loginRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			writeError(c, http.StatusUnauthorized, CodeInvalidCredentials, "Invalid credentials")
			return
		}

		result, err := svc.Login(c.Request.Context(), req.Email, req.Password)
		if err != nil {
			if ErrorCode(err) == CodeInvalidCredentials {
				writeError(c, http.StatusUnauthorized, CodeInvalidCredentials, "Invalid credentials")
				return
			}
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected server error")
			return
		}

		c.JSON(http.StatusOK, result)
	}
}

func CreateAPIKeyHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := contextString(c, "org_id")
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing or invalid token")
			return
		}

		var req createAPIKeyRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			writeError(c, http.StatusBadRequest, CodeInvalidPayload, "Invalid payload")
			return
		}

		result, err := svc.GenerateAPIKey(c.Request.Context(), orgID, req.Name)
		if err != nil {
			if ErrorCode(err) == CodeInvalidPayload {
				writeError(c, http.StatusBadRequest, CodeInvalidPayload, err.Error())
				return
			}
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected server error")
			return
		}

		c.JSON(http.StatusCreated, result)
	}
}

func ListAPIKeysHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := contextString(c, "org_id")
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing or invalid token")
			return
		}

		keys, err := svc.ListAPIKeys(c.Request.Context(), orgID)
		if err != nil {
			if ErrorCode(err) == CodeInvalidPayload {
				writeError(c, http.StatusBadRequest, CodeInvalidPayload, err.Error())
				return
			}
			writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected server error")
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": keys})
	}
}

func RevokeAPIKeyHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, ok := contextString(c, "org_id")
		if !ok {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Missing or invalid token")
			return
		}

		err := svc.RevokeAPIKey(c.Request.Context(), orgID, c.Param("key_id"))
		if err != nil {
			switch ErrorCode(err) {
			case CodeKeyNotFound:
				writeError(c, http.StatusNotFound, CodeKeyNotFound, err.Error())
			case CodeInvalidPayload:
				writeError(c, http.StatusBadRequest, CodeInvalidPayload, err.Error())
			default:
				writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Unexpected server error")
			}
			return
		}

		c.Status(http.StatusNoContent)
	}
}

func contextString(c *gin.Context, key string) (string, bool) {
	value, exists := c.Get(key)
	if !exists {
		return "", false
	}
	text, ok := value.(string)
	return text, ok && text != ""
}

func writeError(c *gin.Context, status int, code, message string) {
	if message == "" {
		message = code
	}
	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    code,
			"message": message,
		},
	})
}
