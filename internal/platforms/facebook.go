package platforms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type FacebookPublisher struct {
	BaseURL    string
	HTTPClient *http.Client
}

func NewFacebookPublisher() *FacebookPublisher {
	return &FacebookPublisher{
		BaseURL:    "https://graph.facebook.com/v22.0",
		HTTPClient: &http.Client{Timeout: 5 * time.Minute},
	}
}

func (p *FacebookPublisher) Publish(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	if len(req.Items) == 0 {
		return nil, errors.New("nenhuma mídia informada para o Facebook")
	}

	if req.MediaType == "video" {
		return p.publishReel(ctx, req)
	}
	return p.publishPhoto(ctx, req)
}

func (p *FacebookPublisher) publishReel(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	base := strings.TrimRight(p.BaseURL, "/")

	// Etapa 1: iniciar sessão de upload de Reel
	startPayload := map[string]string{
		"upload_phase": "start",
		"access_token": req.AccessToken,
	}
	startBody, _ := json.Marshal(startPayload)
	startURL := fmt.Sprintf("%s/%s/video_reels", base, req.AccountExternalID)

	startReq, err := http.NewRequestWithContext(ctx, http.MethodPost, startURL, bytes.NewReader(startBody))
	if err != nil {
		return nil, err
	}
	startReq.Header.Set("Content-Type", "application/json")

	startResp, err := p.HTTPClient.Do(startReq)
	if err != nil {
		return nil, err
	}
	startRespBytes, _ := io.ReadAll(io.LimitReader(startResp.Body, 8192))
	_ = startResp.Body.Close()

	if startResp.StatusCode < 200 || startResp.StatusCode >= 300 {
		return nil, fmt.Errorf("Facebook video_reels start retornou %d: %s", startResp.StatusCode, string(startRespBytes))
	}

	var startParsed struct {
		VideoID   string `json:"video_id"`
		UploadURL string `json:"upload_url"`
	}
	if err := json.Unmarshal(startRespBytes, &startParsed); err != nil || startParsed.VideoID == "" {
		return nil, fmt.Errorf("resposta inesperada do Facebook video_reels start: %s", string(startRespBytes))
	}

	// Etapa 2: enviar URL pública ou stream para rupload.facebook.com
	uploadReq, err := http.NewRequestWithContext(ctx, http.MethodPost, startParsed.UploadURL, nil)
	if err != nil {
		return nil, err
	}
	uploadReq.Header.Set("Authorization", "OAuth "+req.AccessToken)
	uploadReq.Header.Set("file_url", req.Items[0].PublicURL)

	uploadResp, err := p.HTTPClient.Do(uploadReq)
	if err != nil {
		return nil, err
	}
	uploadRespBytes, _ := io.ReadAll(io.LimitReader(uploadResp.Body, 8192))
	_ = uploadResp.Body.Close()

	if uploadResp.StatusCode < 200 || uploadResp.StatusCode >= 300 {
		return nil, fmt.Errorf("Facebook rupload retornou %d: %s", uploadResp.StatusCode, string(uploadRespBytes))
	}

	// Etapa 3: finalizar e publicar o Reel
	finishPayload := map[string]string{
		"upload_phase": "finish",
		"video_id":     startParsed.VideoID,
		"video_state":  "PUBLISHED",
		"description":  req.Caption,
		"access_token": req.AccessToken,
	}
	finishBody, _ := json.Marshal(finishPayload)
	finishReq, err := http.NewRequestWithContext(ctx, http.MethodPost, startURL, bytes.NewReader(finishBody))
	if err != nil {
		return nil, err
	}
	finishReq.Header.Set("Content-Type", "application/json")

	finishResp, err := p.HTTPClient.Do(finishReq)
	if err != nil {
		return nil, err
	}
	finishRespBytes, _ := io.ReadAll(io.LimitReader(finishResp.Body, 8192))
	_ = finishResp.Body.Close()

	if finishResp.StatusCode < 200 || finishResp.StatusCode >= 300 {
		return nil, fmt.Errorf("Facebook video_reels finish retornou %d: %s", finishResp.StatusCode, string(finishRespBytes))
	}

	return &PublishResult{
		ExternalPostID: startParsed.VideoID,
		ExternalURL:    fmt.Sprintf("https://www.facebook.com/reel/%s", startParsed.VideoID),
	}, nil
}

func (p *FacebookPublisher) publishPhoto(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	base := strings.TrimRight(p.BaseURL, "/")

	// Carrossel ou imagem única na Página do Facebook
	if len(req.Items) == 1 {
		payload := map[string]any{
			"url":          req.Items[0].PublicURL,
			"caption":      req.Caption,
			"published":    true,
			"access_token": req.AccessToken,
		}
		body, _ := json.Marshal(payload)
		endpoint := fmt.Sprintf("%s/%s/photos", base, req.AccountExternalID)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")

		resp, err := p.HTTPClient.Do(httpReq)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("Facebook /photos retornou %d: %s", resp.StatusCode, string(respBytes))
		}
		var parsed struct {
			ID     string `json:"id"`
			PostID string `json:"post_id"`
		}
		_ = json.Unmarshal(respBytes, &parsed)
		id := parsed.PostID
		if id == "" {
			id = parsed.ID
		}
		return &PublishResult{ExternalPostID: id}, nil
	}

	// Múltiplas fotos: sobe como unpublished e anexa em /feed
	attached := make([]map[string]string, 0, len(req.Items))
	for _, item := range req.Items {
		payload := map[string]any{
			"url":          item.PublicURL,
			"published":    false,
			"access_token": req.AccessToken,
		}
		body, _ := json.Marshal(payload)
		endpoint := fmt.Sprintf("%s/%s/photos", base, req.AccountExternalID)
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		resp, err := p.HTTPClient.Do(httpReq)
		if err != nil {
			return nil, err
		}
		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("Facebook /photos (album) retornou %d: %s", resp.StatusCode, string(respBytes))
		}
		var parsed struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(respBytes, &parsed)
		if parsed.ID != "" {
			attached = append(attached, map[string]string{"media_fbid": parsed.ID})
		}
	}

	feedPayload := map[string]any{
		"message":        req.Caption,
		"attached_media": attached,
		"access_token":   req.AccessToken,
	}
	feedBody, _ := json.Marshal(feedPayload)
	feedURL := fmt.Sprintf("%s/%s/feed", base, req.AccountExternalID)
	feedReq, err := http.NewRequestWithContext(ctx, http.MethodPost, feedURL, bytes.NewReader(feedBody))
	if err != nil {
		return nil, err
	}
	feedReq.Header.Set("Content-Type", "application/json")

	resp, err := p.HTTPClient.Do(feedReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Facebook /feed retornou %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(respBytes, &parsed)
	return &PublishResult{ExternalPostID: parsed.ID}, nil
}
