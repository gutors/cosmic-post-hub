package storage

import (
	"context"
	"io"
	"time"
)

// MediaStore abstrai o armazenamento de vídeos e imagens (disco local ou Cloudflare R2).
type MediaStore interface {
	DriverName() string
	Save(ctx context.Context, key string, r io.Reader, size int64, contentType string) (int64, error)
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
	Delete(ctx context.Context, key string) error
	PublicURL(key string, ttl time.Duration) (string, error)
}
