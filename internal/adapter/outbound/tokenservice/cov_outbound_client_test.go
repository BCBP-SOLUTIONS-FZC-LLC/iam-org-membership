package tokenservice

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestCovIsServiceAccount_BadURL(t *testing.T) {
	ok, err := NewHTTPClient("://bad", time.Second, nil).IsServiceAccount(context.Background(), uuid.New(), uuid.New())
	require.ErrorContains(t, err, "build request")
	assert.False(t, ok)
}
