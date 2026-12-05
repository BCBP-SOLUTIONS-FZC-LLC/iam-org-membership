package s3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T, endpoint string) *TenantLogoStore {
	t.Helper()
	client := awss3.New(awss3.Options{
		Region:       "ap-south-1",
		Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint: aws.String(endpoint),
		UsePathStyle: true,
		Retryer:      aws.NopRetryer{},
	})
	return NewTenantLogoStore(client, "tenant-logos", 5*time.Minute)
}

func TestPresignPut_BindsKeyTypeAndLength(t *testing.T) {
	s := testStore(t, "http://127.0.0.1:1")
	res, err := s.PresignPut(context.Background(), "tenants/t/branding/logo-x", "image/png", 2048)
	require.NoError(t, err)
	assert.Equal(t, "tenants/t/branding/logo-x", res.ObjectKey)
	assert.Equal(t, 5*time.Minute, res.ExpiresIn)

	u, err := url.Parse(res.URL)
	require.NoError(t, err)
	assert.Equal(t, "/tenant-logos/tenants/t/branding/logo-x", u.Path)
	assert.Equal(t, "300", u.Query().Get("X-Amz-Expires"))
	signed := strings.ToLower(u.Query().Get("X-Amz-SignedHeaders"))
	assert.Contains(t, signed, "content-type", "content type is part of the signature")
	assert.Contains(t, signed, "content-length", "length is part of the signature")
}

func TestHead_ReportsSizeAndType_And_404IsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/present") {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", "1234")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	s := testStore(t, srv.URL)

	info, err := s.Head(context.Background(), "k/present")
	require.NoError(t, err)
	assert.Equal(t, int64(1234), info.Size)
	assert.Equal(t, "image/jpeg", info.ContentType)

	_, err = s.Head(context.Background(), "k/absent")
	assert.ErrorIs(t, err, domain.ErrLogoObjectNotFound)
}

func TestHead_5xxIsDependencyUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	_, err := testStore(t, srv.URL).Head(context.Background(), "k")
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)
}

func TestDelete_IssuesDeleteObject(t *testing.T) {
	var method, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	require.NoError(t, testStore(t, srv.URL).Delete(context.Background(), "tenants/t/branding/logo-y"))
	assert.Equal(t, http.MethodDelete, method)
	assert.Equal(t, "/tenant-logos/tenants/t/branding/logo-y", path)
}
