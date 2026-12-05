package port

import (
	"context"
	"time"
)

// LogoPresign is a presigned PUT slot for one logo upload.
type LogoPresign struct {
	URL       string
	ObjectKey string
	// ExpiresIn is how long URL stays valid.
	ExpiresIn time.Duration
}

// LogoObjectInfo is what a HEAD of a stored logo object reports.
type LogoObjectInfo struct {
	Size        int64
	ContentType string
}

// TenantLogoStore is the S3 side of tenant branding (LLD rev 2.73). Uploads go
// browser -> S3 through a presigned PUT; this service never touches the bytes.
type TenantLogoStore interface {
	// PresignPut returns a short-lived PUT URL for objectKey bound to
	// contentType and byteSize (content-length is part of the signature, so S3
	// rejects an upload of any other length).
	PresignPut(ctx context.Context, objectKey, contentType string, byteSize int64) (*LogoPresign, error)
	// Head reports the stored object's size and content type. A missing
	// object is domain.ErrLogoObjectNotFound.
	Head(ctx context.Context, objectKey string) (*LogoObjectInfo, error)
	// Delete removes objectKey (best effort cleanup of a replaced logo).
	Delete(ctx context.Context, objectKey string) error
}
