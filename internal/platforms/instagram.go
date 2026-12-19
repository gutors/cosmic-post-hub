package platforms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type InstagramPublisher struct {
	BaseURL      string
	HTTPClient   *http.Client
	PollInterval time.Duration
	MaxPollTries int
}

func NewInstagramPublisher() *InstagramPublisher {
	return &InstagramPublisher{
		BaseURL:      "https://graph.facebook.com/v22.0",
		HTTPClient:   &http.Client{Timeout: 2 * time.Minute},
		PollInterval: 4 * time.Second,
		MaxPollTries: 30,
	}
}

func (p *InstagramPublisher) Publish(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	if len(req.Items) == 0 {
		return nil, errors.New("nenhuma mídia informada para o Instagram")
	}

	collaborators := sanitizeCollaborators(req.Collaborators)
	var containerID string
	var err error

	switch req.MediaType {
	case "carousel":
		containerID, err = p.createCarouselContainer(ctx, req, collaborators)
	case "video":
		containerID, err = p.createReelsContainer(ctx, req, collaborators)
	default:
		containerID, err = p.createImageContainer(ctx, req, collaborators)
	}
	if err != nil {
		return nil, err
	}

	if err := p.waitContainerReady(ctx, containerID, req.AccessToken); err != nil {
		return nil, err
	}

	publishID, err := p.publishContainer(ctx, req.AccountExternalID, containerID, req.AccessToken)
	if err != nil {
		return nil, err
	}

	return &PublishResult{
		ExternalPostID: publishID,
		CollabPending:  len(collaborators) > 0,
	}, nil
}

func (p *InstagramPublisher) createReelsContainer(
	ctx context.Context,
	req PublishRequest,
	collaborators []string,
) (string, error) {
	payload := map[string]any{
		"media_type":    "REELS",
		"video_url":     req.Items[0].PublicURL,
		"caption":       req.Caption,
		"share_to_feed": true,
		"access_token":  req.AccessToken,
	}
	if len(collaborators) > 0 {
		payload["collaborators"] = collaborators
	}
	return p.postMediaContainer(ctx, req.AccountExternalID, payload)
}

func (p *InstagramPublisher) createImageContainer(
	ctx context.Context,
	req PublishRequest,
	collaborators []string,
) (string, error) {
	payload := map[string]any{
		"image_url":    req.Items[0].PublicURL,
		"caption":      req.Caption,
		"access_token": req.AccessToken,
	}
	if len(collaborators) > 0 {
		payload["collaborators"] = collaborators
	}
	return p.postMediaContainer(ctx, req.AccountExternalID, payload)
}

func (p *InstagramPublisher) createCarouselContainer(
	ctx context.Context,
	req PublishRequest,
	collaborators []string,
) (string, error) {
	if len(req.Items) < 2 {
		return p.createImageContainer(ctx, req, collaborators)
	}

	childIDs := make([]string, 0, len(req.Items))
	for _, item := range req.Items {
		childPayload := map[string]any{
			"is_carousel_item": true,
			"access_token":     req.AccessToken,
		}
		if strings.HasPrefix(item.MimeType, "video/") {
			childPayload["media_type"] = "VIDEO"
			childPayload["video_url"] = item.PublicURL
		} else {
			childPayload["image_url"] = item.PublicURL
		}

		childID, err := p.postMediaContainer(ctx, req.AccountExternalID, childPayload)
		if err != nil {
			return "", fmt.Errorf("erro ao criar item do carrossel IG: %w", err)
		}

		if strings.HasPrefix(item.MimeType, "video/") {
			if err := p.waitContainerReady(ctx, childID, req.AccessToken); err != nil {
				return "", err
			}
		}
		childIDs = append(childIDs, childID)
	}

	parentPayload := map[string]any{
		"media_type":   "CAROUSEL",
		"children":     childIDs,
		"caption":      req.Caption,
		"access_token": req.AccessToken,
	}
	if len(collaborators) > 0 {
		parentPayload["collaborators"] = collaborators
	}

	return p.postMediaContainer(ctx, req.AccountExternalID, parentPayload)
}

func (p *InstagramPublisher) postMediaContainer(
	ctx context.Context,
	igUserID string,
	payload map[string]any,
) (string, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("%s/%s/media", strings.TrimRight(p.BaseURL, "/"), igUserID)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.HTTPClient.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Instagram /media retornou %d: %s", resp.StatusCode, string(respBody))
	}

	var parsed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil || parsed.ID == "" {
		return "", fmt.Errorf("resposta inesperada do Instagram /media: %s", string(respBody))
	}
	return parsed.ID, nil
}

func (p *InstagramPublisher) waitContainerReady(
	ctx context.Context,
	containerID string,
	accessToken string,
) error {
	endpoint := fmt.Sprintf(
		"%s/%s?fields=status_code,status&access_token=%s",
		strings.TrimRight(p.BaseURL, "/"),
		containerID,
		url.QueryEscape(accessToken),
	)

	for i := 0; i < p.MaxPollTries; i++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return err
		}

		resp, err := p.HTTPClient.Do(httpReq)
		if err != nil {
			return err
		}

		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()

		var status struct {
			StatusCode string `json:"status_code"`
			Status     string `json:"status"`
		}
		if err := json.Unmarshal(respBody, &status); err == nil {
			switch strings.ToUpper(status.StatusCode) {
			case "FINISHED", "PUBLISHED", "":
				return nil
			case "ERROR", "EXPIRED":
				return fmt.Errorf("Instagram falhou ao processar mídia (%s): %s", status.StatusCode, status.Status)
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.PollInterval):
		}
	}

	return errors.New("tempo esgotado aguardando processamento do container no Instagram")
}

func (p *InstagramPublisher) publishContainer(
	ctx context.Context,
	igUserID string,
	creationID string,
	accessToken string,
) (string, error) {
	payload := map[string]string{
		"creation_id":  creationID,
		"access_token": accessToken,
	}
	bodyBytes, _ := json.Marshal(payload)

	endpoint := fmt.Sprintf("%s/%s/media_publish", strings.TrimRight(p.BaseURL, "/"), igUserID)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.HTTPClient.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Instagram /media_publish retornou %d: %s", resp.StatusCode, string(respBody))
	}

	var parsed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil || parsed.ID == "" {
		return "", fmt.Errorf("resposta inesperada do Instagram /media_publish: %s", string(respBody))
	}
	return parsed.ID, nil
}

func sanitizeCollaborators(list []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, 3)
	for _, raw := range list {
		handle := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		if handle == "" {
			continue
		}
		lower := strings.ToLower(handle)
		if _, exists := seen[lower]; exists {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, handle)
		if len(out) == 3 {
			break
		}
	}
	return out
}
