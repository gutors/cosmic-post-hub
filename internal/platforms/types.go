package platforms

import (
	"context"
	"io"
)

type MediaItem struct {
	PublicURL string
	MimeType  string
	SizeBytes int64
	Open      func(ctx context.Context) (io.ReadCloser, int64, error)
}

type PublishRequest struct {
	AccountExternalID string
	AccessToken       string
	RefreshToken      string
	MediaType         string // "video", "image", "carousel"
	Items             []MediaItem
	Title             string
	Caption           string
	Collaborators     []string
	TikTokMode        string // "inbox" ou "direct"
	TikTokPrivacy     string // "PUBLIC_TO_EVERYONE", "SELF_ONLY", etc.
}

type PublishResult struct {
	ExternalPostID string
	ExternalURL    string
	CollabPending  bool
	Note           string
	NewAccessToken string
}

type Publisher interface {
	Publish(ctx context.Context, req PublishRequest) (*PublishResult, error)
}
