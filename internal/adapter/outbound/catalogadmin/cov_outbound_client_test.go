package catalogadmin

import (
	"context"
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

func TestCovUnparsableBaseURL(t *testing.T) {
	c := NewHTTPClient("://bad", time.Second, nil)
	_, err := c.Departments(context.Background())
	require.ErrorContains(t, err, "missing protocol scheme")
	_, err = c.Plans(context.Background())
	require.ErrorContains(t, err, "missing protocol scheme")
	_, err = c.Roles(context.Background(), uuid.New())
	require.ErrorContains(t, err, "missing protocol scheme")
}

func TestCovRoles_TransportError(t *testing.T) {
	log := &covLogger{}
	c := NewHTTPClient("http://127.0.0.1:1", time.Second, log)
	roles, err := c.Roles(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Nil(t, roles)
	assert.NotEmpty(t, log.warns)
}

func TestCovRoles_BadJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{not json"))
	}))
	defer srv.Close()
	roles, err := NewHTTPClient(srv.URL, time.Second, nil).Roles(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Nil(t, roles)
}
