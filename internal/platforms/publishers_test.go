package platforms

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(status int, payload any) *http.Response {
	raw, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(raw)),
	}
}

func TestInstagramPublishReelWithCollaborators(t *testing.T) {
	var receivedCollabs []string
	var publishedCreationID string

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/media"):
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				if raw, ok := body["collaborators"].([]any); ok {
					for _, item := range raw {
						if s, ok := item.(string); ok {
							receivedCollabs = append(receivedCollabs, s)
						}
					}
				}
				return jsonResponse(http.StatusOK, map[string]string{"id": "container_123"}), nil

			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/container_123"):
				return jsonResponse(http.StatusOK, map[string]string{"status_code": "FINISHED"}), nil

			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/media_publish"):
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				publishedCreationID = body["creation_id"]
				return jsonResponse(http.StatusOK, map[string]string{"id": "ig_post_999"}), nil

			default:
				return jsonResponse(http.StatusNotFound, map[string]string{"error": "not found"}), nil
			}
		}),
	}

	pub := &InstagramPublisher{
		BaseURL:      "https://graph.facebook.com/v22.0",
		HTTPClient:   client,
		PollInterval: 1 * time.Millisecond,
		MaxPollTries: 3,
	}

	res, err := pub.Publish(context.Background(), PublishRequest{
		AccountExternalID: "17841400001",
		AccessToken:       "token-test",
		MediaType:         "video",
		Caption:           "Praia de Maragogi!",
		Collaborators:     []string{"@tudosobremaragogi", "cosmicaventuratravel"},
		Items: []MediaItem{
			{PublicURL: "https://post.cosmic.com/media/1.mp4", MimeType: "video/mp4"},
		},
	})
	if err != nil {
		t.Fatalf("erro ao publicar Reel IG: %v", err)
	}

	if res.ExternalPostID != "ig_post_999" {
		t.Fatalf("ID esperado ig_post_999, obtido %s", res.ExternalPostID)
	}
	if !res.CollabPending {
		t.Fatal("esperado CollabPending=true quando há colaboradores")
	}
	if publishedCreationID != "container_123" {
		t.Fatalf("creation_id esperado container_123, obtido %s", publishedCreationID)
	}
	if len(receivedCollabs) != 2 || receivedCollabs[0] != "tudosobremaragogi" {
		t.Fatalf("colaboradores enviados inesperados: %+v", receivedCollabs)
	}
}

func TestTikTokInboxUploadFlow(t *testing.T) {
	putReceived := false
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v2/post/publish/inbox/video/init/":
				return jsonResponse(http.StatusOK, map[string]any{
					"data": map[string]string{
						"publish_id": "tt_pub_123",
						"upload_url": "https://upload.tiktokapis.com/upload-target",
					},
					"error": map[string]string{"code": "ok"},
				}), nil
			case r.Method == http.MethodPut && r.URL.Path == "/upload-target":
				putReceived = true
				return jsonResponse(http.StatusCreated, map[string]string{}), nil
			default:
				return jsonResponse(http.StatusNotFound, map[string]string{}), nil
			}
		}),
	}

	pub := &TikTokPublisher{
		BaseURL:    "https://open.tiktokapis.com",
		HTTPClient: client,
	}

	fakeVideo := []byte("fake-mp4-video-content")
	res, err := pub.Publish(context.Background(), PublishRequest{
		AccessToken: "tt-token",
		MediaType:   "video",
		TikTokMode:  "inbox",
		Items: []MediaItem{
			{
				MimeType:  "video/mp4",
				SizeBytes: int64(len(fakeVideo)),
				Open: func(_ context.Context) (io.ReadCloser, int64, error) {
					return io.NopCloser(bytes.NewReader(fakeVideo)), int64(len(fakeVideo)), nil
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("erro ao enviar vídeo TikTok Inbox: %v", err)
	}
	if !putReceived {
		t.Fatal("PUT do vídeo para TikTok não foi executado")
	}
	if res.ExternalPostID != "tt_pub_123" {
		t.Fatalf("publish_id esperado tt_pub_123, obtido %s", res.ExternalPostID)
	}
}
