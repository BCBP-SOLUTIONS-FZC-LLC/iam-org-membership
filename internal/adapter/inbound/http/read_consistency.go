package http

import (
	"strings"

	"github.com/gin-gonic/gin"
)

// Fresh reads (I-8 and I-17, LLD rev 2.79). A request with
// `Cache-Control: no-cache` is answered without any cache, and only such an
// answer carries `X-Read-Consistency: fresh`: platform-token-issuer refuses an
// answer that lacks it.
const (
	headerReadConsistency = "X-Read-Consistency"
	readConsistencyFresh  = "fresh"
)

// wantsFreshRead reports whether any Cache-Control header of the request holds
// the no-cache directive.
func wantsFreshRead(c *gin.Context) bool {
	for _, value := range c.Request.Header.Values("Cache-Control") {
		for _, directive := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(directive), "no-cache") {
				return true
			}
		}
	}
	return false
}

// markFreshRead marks an answer built without any cache. Call it only on a
// path that read the database, never on the cached path.
func markFreshRead(c *gin.Context) {
	c.Header(headerReadConsistency, readConsistencyFresh)
}
