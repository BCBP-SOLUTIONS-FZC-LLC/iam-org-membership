package unit_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	covs3 "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/adapter/outbound/s3"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
)

func covLogoStore(endpoint string, creds aws.CredentialsProvider) *covs3.TenantLogoStore {
	if creds == nil {
		creds = credentials.NewStaticCredentialsProvider("test", "test", "")
	}
	return covs3.NewTenantLogoStore(awss3.New(awss3.Options{
		Region:       "ap-south-1",
		Credentials:  creds,
		BaseEndpoint: aws.String(endpoint),
		UsePathStyle: true,
		Retryer:      aws.NopRetryer{},
	}), "tenant-logos", 5*time.Minute)
}

func covLogoServer(t *testing.T, h http.HandlerFunc) *covs3.TenantLogoStore {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return covLogoStore(srv.URL, nil)
}

func covStatus(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func TestCovLogoStore_PresignPutBindsKeyTypeAndLength(t *testing.T) {
	res, err := covLogoStore("http://127.0.0.1:1", nil).PresignPut(context.Background(), "tenants/t/branding/logo-x", "image/png", 2048)
	require.NoError(t, err)
	assert.Equal(t, "tenants/t/branding/logo-x", res.ObjectKey)
	assert.Equal(t, 5*time.Minute, res.ExpiresIn)
	u, err := url.Parse(res.URL)
	require.NoError(t, err)
	assert.Equal(t, "/tenant-logos/tenants/t/branding/logo-x", u.Path)
	signed := strings.ToLower(u.Query().Get("X-Amz-SignedHeaders"))
	assert.Contains(t, signed, "content-type")
	assert.Contains(t, signed, "content-length")
}

func TestCovLogoStore_PresignFailureIsDependencyUnavailable(t *testing.T) {
	creds := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{}, errors.New("no credentials")
	})
	_, err := covLogoStore("http://127.0.0.1:1", creds).PresignPut(context.Background(), "k", "image/png", 1)
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)
}

func TestCovLogoStore_DomainErrorPassesThrough(t *testing.T) {
	want := domain.NewError(domain.ErrConflict, "cov")
	creds := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{}, want
	})
	_, err := covLogoStore("http://127.0.0.1:1", creds).PresignPut(context.Background(), "k", "image/png", 1)
	assert.ErrorIs(t, err, domain.ErrConflict)
	assert.NotErrorIs(t, err, domain.ErrDependencyUnavailable)
}

func TestCovLogoStore_Head(t *testing.T) {
	s := covLogoServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/present") {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", "1234")
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	info, err := s.Head(context.Background(), "k/present")
	require.NoError(t, err)
	assert.Equal(t, int64(1234), info.Size)
	assert.Equal(t, "image/jpeg", info.ContentType)

	_, err = s.Head(context.Background(), "k/absent")
	assert.ErrorIs(t, err, domain.ErrLogoObjectNotFound)

	_, err = covLogoServer(t, covStatus(http.StatusServiceUnavailable)).Head(context.Background(), "k")
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)

	_, err = covLogoServer(t, covStatus(http.StatusForbidden)).Head(context.Background(), "k")
	require.Error(t, err)
	assert.NotErrorIs(t, err, domain.ErrLogoObjectNotFound)
	assert.NotErrorIs(t, err, domain.ErrDependencyUnavailable)
}

func TestCovLogoStore_Delete(t *testing.T) {
	var method, path string
	s := covLogoServer(t, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	})
	require.NoError(t, s.Delete(context.Background(), "tenants/t/branding/logo-y"))
	assert.Equal(t, http.MethodDelete, method)
	assert.Equal(t, "/tenant-logos/tenants/t/branding/logo-y", path)

	err := covLogoServer(t, covStatus(http.StatusInternalServerError)).Delete(context.Background(), "k")
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)

	// 4xx is a permission or config fault, not an outage.
	err = covLogoServer(t, covStatus(http.StatusForbidden)).Delete(context.Background(), "k")
	var httpErr *smithyhttp.ResponseError
	require.ErrorAs(t, err, &httpErr)
	assert.Equal(t, http.StatusForbidden, httpErr.HTTPStatusCode())
	assert.NotErrorIs(t, err, domain.ErrDependencyUnavailable)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = covLogoStore("http://127.0.0.1:1", nil).Delete(ctx, "k")
	assert.ErrorIs(t, err, context.Canceled)
	assert.NotErrorIs(t, err, domain.ErrDependencyUnavailable)
}

func TestCovLogoStore_UnreachableIsDependencyUnavailable(t *testing.T) {
	err := covLogoStore("http://127.0.0.1:1", nil).Delete(context.Background(), "k")
	assert.ErrorIs(t, err, domain.ErrDependencyUnavailable)
}
