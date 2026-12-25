package groupmappingclient

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// covLogger records Warn messages.
type covLogger struct {
	mu    sync.Mutex
	warns []string
}

func (l *covLogger) Debug(string, map[string]any) {}
func (l *covLogger) Info(string, map[string]any)  {}
func (l *covLogger) Error(string, map[string]any) {}
func (l *covLogger) Warn(msg string, _ map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, msg)
}

func TestCovWarn_ForwardsToLogger(t *testing.T) {
	log := &covLogger{}
	NewHTTPClient("", time.Second, log).warn("hello", "k", "v")
	assert.Equal(t, []string{"hello"}, log.warns)
}

func TestCovResolveGroups_TruncatesToGMSMax(t *testing.T) {
	var got int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Groups []string `json:"groups"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = len(body.Groups)
		_, _ = w.Write([]byte(`{"dept_mappings":[],"dept_role_mappings":[],"tenant_role_mappings":[]}`))
	}))
	defer srv.Close()
	log := &covLogger{}
	groups := make([]string, maxGroupsPerResolution+5)
	for i := range groups {
		groups[i] = "g"
	}
	_, err := NewHTTPClient(srv.URL, 5*time.Second, log).ResolveGroups(context.Background(), uuid.New(), groups)
	require.NoError(t, err)
	assert.Equal(t, maxGroupsPerResolution, got)
	assert.Len(t, log.warns, 1)
}

func TestCovResolveGroups_BadURL(t *testing.T) {
	_, err := NewHTTPClient("://bad", time.Second, nil).ResolveGroups(context.Background(), uuid.New(), []string{"a"})
	require.ErrorContains(t, err, "build request")
}
