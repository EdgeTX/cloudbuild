package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/edgetx/cloudbuild/auth"
	"github.com/gin-gonic/gin"
)

var (
	ErrBadBearerToken = errors.New("missing or incorrectly formatted bearer token")
)

func splitAuthToken(token string) (string, string, error) {
	parts := strings.Split(token, "-")
	if len(parts) != 2 {
		return "", "", ErrBadBearerToken
	}
	accessKey := parts[0]
	secretKey := parts[1]
	return accessKey, secretKey, nil
}

func extractBearerToken(header string) (string, string, error) {
	if header == "" {
		return "", "", ErrBadBearerToken
	}

	bearerToken := strings.Split(header, "Bearer ")
	if len(bearerToken) != 2 {
		return "", "", ErrBadBearerToken
	}

	return splitAuthToken(bearerToken[1])
}

// Authenticator checks the credentials of a request.
type Authenticator interface {
	Authenticate(accessKey, secretKey string, role auth.Role) (*auth.AuthToken, error)
}

// tokenKey is where the handler finds the token of the request.
const tokenKey = "token"

// BearerAuth only calls the handler for requests with a token of the role.
func BearerAuth(authenticator Authenticator, role auth.Role, handler gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHdr := c.GetHeader("Authorization")
		if authHdr == "" {
			c.AbortWithStatus(
				http.StatusUnauthorized,
			)
			return
		}
		accessKey, secretKey, err := extractBearerToken(authHdr)
		if err != nil {
			c.AbortWithStatusJSON(
				http.StatusBadRequest,
				NewErrorResponse(err.Error()),
			)
			return
		}
		token, err := authenticator.Authenticate(accessKey, secretKey, role)
		if errors.Is(err, auth.ErrWrongRole) {
			c.AbortWithStatusJSON(
				http.StatusForbidden,
				NewErrorResponse(err.Error()),
			)
			return
		}
		if err != nil {
			c.AbortWithStatusJSON(
				http.StatusBadRequest,
				NewErrorResponse(err.Error()),
			)
			return
		}
		c.Set(tokenKey, token)
		handler(c)
	}
}
