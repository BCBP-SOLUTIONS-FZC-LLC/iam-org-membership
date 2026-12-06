package http

import (
	"encoding/base64"
	"encoding/json"
	"strconv"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/gin-gonic/gin"
)

// parseLimitParam reads the ?limit= page size shared by every cursor-paginated
// list route: 1..100, default 50 (LLD §17 invalid_limit / PAGE-4).
func parseLimitParam(c *gin.Context) (int, error) {
	limit := 50
	if s, exists := c.GetQuery("limit"); exists {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 || n > 100 {
			return 0, domain.NewError(domain.ErrValidation, "invalid limit").
				WithDetails(map[string]any{"code": "invalid_limit"})
		}
		limit = n
	}
	return limit, nil
}

// decodeCursorParam decodes the opaque ?cursor= (base64url of JSON) into out
// and reports whether one was supplied. A malformed value is 400
// invalid_cursor.
func decodeCursorParam(c *gin.Context, out any) (bool, error) {
	raw := c.Query("cursor")
	if raw == "" {
		return false, nil
	}
	bad := domain.NewError(domain.ErrValidation, "invalid cursor").
		WithDetails(map[string]any{"code": "invalid_cursor"})
	if len(raw) > 512 {
		return false, bad
	}
	decoded, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		return false, bad
	}
	if err := json.Unmarshal(decoded, out); err != nil {
		return false, bad
	}
	return true, nil
}

// encodeCursor is the inverse of decodeCursorParam.
func encodeCursor(cur any) string {
	b, _ := json.Marshal(cur)
	return base64.URLEncoding.EncodeToString(b)
}
