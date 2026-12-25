// Phase 19 — catalogadmin HTTP client JSON-decode error branches.
//
// Covers the path where the server returns 200 OK with Content-Type:
// application/json but an invalid JSON body, triggering the
// json.NewDecoder(...).Decode(&out) error return in both Departments (CAT-I1)
// and Plans (CAT-I2).
package catalogadmin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDepartments_MalformedJSON_DecodeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("this is not valid json {{{"))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Departments(context.Background())
	require.Error(t, err)
	assert.Error(t, err, "Departments must surface the JSON decode error")
}

func TestPlans_MalformedJSON_DecodeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("this is not valid json {{{"))
	}))
	defer srv.Close()

	c := NewHTTPClient(srv.URL, 5*time.Second, nil)
	_, err := c.Plans(context.Background())
	require.Error(t, err)
	assert.Error(t, err, "Plans must surface the JSON decode error")
}

// catalog-admin-config sends trial_profiles as an object keyed by profile name
// (CD-51). Core does not use it, and it must not fail the plan fetch.
func TestPlans_TrialProfilesObject_Decodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"plans":[{"code":"starter","display_name":"Starter","workflow_template_limit":5,
			"tender_limit":null,"llm_token_quota_monthly":null,"trial_duration_days":14,"custom_branding":"none",
			"feature_set":{"chat_integrations":true},"record_version":1,
			"trial_profiles":{"reduced_plan":{"tender_limit":10,"record_version":1}}}],"record_versions":{"starter":1}}`))
	}))
	defer srv.Close()

	plans, err := NewHTTPClient(srv.URL, 5*time.Second, nil).Plans(context.Background())
	require.NoError(t, err)
	require.Len(t, plans, 1)
	assert.Equal(t, 14, plans[0].TrialDurationDays)
	assert.Equal(t, map[string]any{"chat_integrations": true}, plans[0].FeatureSet)
}
