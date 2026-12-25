// Package s3 is the S3 adapter for tenant branding (LLD rev 2.73): presigned
// logo uploads, HEAD verification at confirm, and cleanup of a replaced logo.
// The bytes never pass through this service.
package s3

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-org-membership/internal/core/port"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

// TenantLogoStore implements port.TenantLogoStore against one bucket.
type TenantLogoStore struct {
	client        *s3.Client
	presignClient *s3.PresignClient
	bucket        string
	presignExpiry time.Duration
}

var _ port.TenantLogoStore = (*TenantLogoStore)(nil)

// NewTenantLogoStore builds the store. presignExpiry bounds how long an upload
// URL (a bearer credential for the upload slot) stays valid.
func NewTenantLogoStore(client *s3.Client, bucket string, presignExpiry time.Duration) *TenantLogoStore {
	return &TenantLogoStore{
		client:        client,
		presignClient: s3.NewPresignClient(client),
		bucket:        bucket,
		presignExpiry: presignExpiry,
	}
}

// PresignPut signs a PUT bound to contentType and byteSize: the content-type
// and content-length headers are part of the signature, so S3 refuses an
// upload of another type or length (MIME spoofing and oversize are stopped at
// the edge; confirm re-checks both with a HEAD).
func (s *TenantLogoStore) PresignPut(ctx context.Context, objectKey, contentType string, byteSize int64) (*port.LogoPresign, error) {
	in := &s3.PutObjectInput{
		Bucket:               aws.String(s.bucket),
		Key:                  aws.String(objectKey),
		ContentType:          aws.String(contentType),
		ContentLength:        aws.Int64(byteSize),
		ServerSideEncryption: s3types.ServerSideEncryptionAwsKms,
	}
	req, err := s.presignClient.PresignPutObject(ctx, in, s3.WithPresignExpires(s.presignExpiry))
	if err != nil {
		return nil, wrapS3Err(fmt.Errorf("presign put: %w", err))
	}
	return &port.LogoPresign{URL: req.URL, ObjectKey: objectKey, ExpiresIn: s.presignExpiry}, nil
}

// Head returns the object's size and content type, or
// domain.ErrLogoObjectNotFound when it does not exist.
func (s *TenantLogoStore) Head(ctx context.Context, objectKey string) (*port.LogoObjectInfo, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		var nf *s3types.NotFound
		var nsk *s3types.NoSuchKey
		if errors.As(err, &nf) || errors.As(err, &nsk) {
			return nil, domain.NewError(domain.ErrLogoObjectNotFound, "the logo has not been uploaded to the issued object key")
		}
		var httpErr *smithyhttp.ResponseError
		if errors.As(err, &httpErr) && httpErr.HTTPStatusCode() == 404 {
			return nil, domain.NewError(domain.ErrLogoObjectNotFound, "the logo has not been uploaded to the issued object key")
		}
		return nil, wrapS3Err(fmt.Errorf("head object: %w", err))
	}
	return &port.LogoObjectInfo{Size: aws.ToInt64(out.ContentLength), ContentType: aws.ToString(out.ContentType)}, nil
}

// Delete removes the object. S3 reports success for an absent key.
func (s *TenantLogoStore) Delete(ctx context.Context, objectKey string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		return wrapS3Err(fmt.Errorf("delete object: %w", err))
	}
	return nil
}

// wrapS3Err classifies S3 failures: 5xx and network errors are
// dependency_unavailable (503); domain errors and context ends pass through;
// a 4xx is a configuration or permission fault and is left as is (500).
func wrapS3Err(err error) error {
	if err == nil {
		return nil
	}
	var de *domain.DomainError
	if errors.As(err, &de) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var httpErr *smithyhttp.ResponseError
	if errors.As(err, &httpErr) {
		// Status 0 is a request that got no response (refused, reset): the SDK
		// reports it as a ResponseError too.
		if status := httpErr.HTTPStatusCode(); status == 0 || status >= 500 {
			return domain.NewError(domain.ErrDependencyUnavailable, "storage service unavailable")
		}
		return err
	}
	return domain.NewError(domain.ErrDependencyUnavailable, "storage service unreachable")
}
