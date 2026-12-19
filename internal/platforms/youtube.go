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
	"strconv"
	"strings"
	"time"
)

type YouTubePublisher struct {
	UploadBaseURL string
	TokenURL      string
	ClientID      string
	ClientSecret  string
	HTTPClient    *http.Client
}

func NewYouTubePublisher(clientID string, clientSecret string) *YouTubePublisher {
	return &YouTubePublisher{
		UploadBaseURL: "https://www.googleapis.com/upload/youtube/v3/videos",
		TokenURL:      "https://oauth2.googleapis.com/token",
		ClientID:      clientID,
		ClientSecret:  clientSecret,
		HTTPClient:    &http.Client{Timeout: 15 * time.Minute},
	}
}

func (p *YouTubePublisher) RefreshAccessToken(ctx context.Context, refreshToken string) (string, error) {
	if refreshToken == "" || p.ClientID == "" || p.ClientSecret == "" {
		return "", errors.New("refresh token ou credenciais Google ausentes")
	}

	form := url.Values{}
	form.Set("client_id", p.ClientID)
	form.Set("client_secret", p.ClientSecret)
	form.Set("refresh_token", refreshToken)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("erro ao renovar token YouTube (%d): %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.AccessToken == "" {
		return "", fmt.Errorf("resposta inválida na renovação do token YouTube: %s", string(body))
	}

	return parsed.AccessToken, nil
}

func (p *YouTubePublisher) Publish(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	if req.MediaType != "video" || len(req.Items) == 0 {
		return nil, errors.New("YouTube Data API aceita apenas vídeos (Shorts ou vídeos tradicionais)")
	}

	accessToken := req.AccessToken
	newToken := ""
	if req.RefreshToken != "" && p.ClientID != "" && p.ClientSecret != "" {
		if refreshed, err := p.RefreshAccessToken(ctx, req.RefreshToken); err == nil {
			accessToken = refreshed
			newToken = refreshed
		}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = firstLineOrFallback(req.Caption, "Cosmic Aventura #shorts")
	}
	if len([]rune(title)) > 100 {
		title = string([]rune(title)[:97]) + "..."
	}

	metadata := map[string]any{
		"snippet": map[string]any{
			"title":       title,
			"description": req.Caption,
			"categoryId":  "19", // Travel & Events
		},
		"status": map[string]any{
			"privacyStatus":           "public",
			"selfDeclaredMadeForKids": false,
		},
	}
	metaBytes, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}

	item := req.Items[0]
	reader, size, err := item.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("erro ao abrir vídeo para upload no YouTube: %w", err)
	}
	defer reader.Close()

	// Etapa 1: inicia sessão de upload resumível
	initURL := p.UploadBaseURL + "?uploadType=resumable&part=snippet,status"
	initReq, err := http.NewRequestWithContext(ctx, http.MethodPost, initURL, bytes.NewReader(metaBytes))
	if err != nil {
		return nil, err
	}
	initReq.Header.Set("Authorization", "Bearer "+accessToken)
	initReq.Header.Set("Content-Type", "application/json; charset=UTF-8")
	initReq.Header.Set("X-Upload-Content-Type", item.MimeType)
	if size > 0 {
		initReq.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	}

	initResp, err := p.HTTPClient.Do(initReq)
	if err != nil {
		return nil, err
	}
	initRespBody, _ := io.ReadAll(io.LimitReader(initResp.Body, 4096))
	_ = initResp.Body.Close()

	if initResp.StatusCode < 200 || initResp.StatusCode >= 300 {
		return nil, fmt.Errorf("YouTube resumable init retornou %d: %s", initResp.StatusCode, string(initRespBody))
	}

	uploadLocation := initResp.Header.Get("Location")
	if uploadLocation == "" {
		return nil, errors.New("YouTube não retornou cabeçalho Location para upload")
	}

	// Etapa 2: streaming direto do arquivo de vídeo sem carregar tudo na RAM
	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadLocation, reader)
	if err != nil {
		return nil, err
	}
	putReq.Header.Set("Content-Type", item.MimeType)
	if size > 0 {
		putReq.ContentLength = size
	}

	putResp, err := p.HTTPClient.Do(putReq)
	if err != nil {
		return nil, err
	}
	defer putResp.Body.Close()

	putBody, _ := io.ReadAll(io.LimitReader(putResp.Body, 8192))
	if putResp.StatusCode < 200 || putResp.StatusCode >= 300 {
		return nil, fmt.Errorf("YouTube upload retornou %d: %s", putResp.StatusCode, string(putBody))
	}

	var parsed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(putBody, &parsed); err != nil || parsed.ID == "" {
		return nil, fmt.Errorf("resposta inesperada do YouTube após upload: %s", string(putBody))
	}

	return &PublishResult{
		ExternalPostID: parsed.ID,
		ExternalURL:    fmt.Sprintf("https://youtube.com/shorts/%s", parsed.ID),
		NewAccessToken: newToken,
	}, nil
}

func firstLineOrFallback(text string, fallback string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return fallback
	}
	if idx := strings.IndexByte(trimmed, '\n'); idx > 0 {
		return strings.TrimSpace(trimmed[:idx])
	}
	return trimmed
}
