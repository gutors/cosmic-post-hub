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

type TikTokPublisher struct {
	BaseURL    string
	HTTPClient *http.Client
}

type TikTokCreatorInfo struct {
	CreatorNickname     string   `json:"creator_nickname"`
	PrivacyLevelOptions []string `json:"privacy_level_options"`
	CommentDisabled     bool     `json:"comment_disabled"`
	DuetDisabled        bool     `json:"duet_disabled"`
	StitchDisabled      bool     `json:"stitch_disabled"`
	MaxVideoDurationSec int      `json:"max_video_post_duration_sec"`
}

func NewTikTokPublisher() *TikTokPublisher {
	return &TikTokPublisher{
		BaseURL:    "https://open.tiktokapis.com",
		HTTPClient: &http.Client{Timeout: 10 * time.Minute},
	}
}

// QueryCreatorInfo consulta opções dinâmicas do criador (obrigatório para auditoria Direct Post).
func (p *TikTokPublisher) QueryCreatorInfo(ctx context.Context, accessToken string) (*TikTokCreatorInfo, error) {
	endpoint := strings.TrimRight(p.BaseURL, "/") + "/v2/post/publish/creator_info/query/"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := p.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("TikTok creator_info retornou %d: %s", resp.StatusCode, string(body))
	}

	var parsed struct {
		Data TikTokCreatorInfo `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	return &parsed.Data, nil
}

func (p *TikTokPublisher) Publish(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	if len(req.Items) == 0 {
		return nil, errors.New("nenhuma mídia informada para o TikTok")
	}

	if req.MediaType == "carousel" || req.MediaType == "image" {
		return p.publishPhotoCarousel(ctx, req)
	}

	if strings.EqualFold(req.TikTokMode, "direct") {
		return p.publishVideoDirect(ctx, req)
	}
	return p.publishVideoInbox(ctx, req)
}

// publishVideoInbox envia o vídeo como rascunho direto na Inbox do TikTok (funciona no Dia 1 sem auditoria).
func (p *TikTokPublisher) publishVideoInbox(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	item := req.Items[0]
	reader, size, err := item.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("erro ao abrir vídeo para TikTok Inbox: %w", err)
	}
	defer reader.Close()

	if size <= 0 {
		return nil, errors.New("tamanho do vídeo inválido para upload no TikTok")
	}

	initPayload := map[string]any{
		"source_info": map[string]any{
			"source":            "FILE_UPLOAD",
			"video_size":        size,
			"chunk_size":        size,
			"total_chunk_count": 1,
		},
	}

	publishID, uploadURL, err := p.initUpload(
		ctx,
		"/v2/post/publish/inbox/video/init/",
		req.AccessToken,
		initPayload,
	)
	if err != nil {
		return nil, err
	}

	if err := p.uploadSingleChunk(ctx, uploadURL, item.MimeType, reader, size); err != nil {
		return nil, err
	}

	return &PublishResult{
		ExternalPostID: publishID,
		Note:           "Enviado para a Inbox (Rascunhos) do TikTok. Abra o app no celular para finalizar.",
	}, nil
}

// publishVideoDirect publica diretamente no feed do TikTok (requer auditoria Direct Post aprovada para público).
func (p *TikTokPublisher) publishVideoDirect(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	item := req.Items[0]
	reader, size, err := item.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("erro ao abrir vídeo para TikTok Direct: %w", err)
	}
	defer reader.Close()

	privacy := req.TikTokPrivacy
	if privacy == "" {
		privacy = "PUBLIC_TO_EVERYONE"
	}

	initPayload := map[string]any{
		"post_info": map[string]any{
			"title":           truncateRunes(req.Caption, 2200),
			"privacy_level":   privacy,
			"disable_duet":    false,
			"disable_comment": false,
			"disable_stitch":  false,
		},
		"source_info": map[string]any{
			"source":            "FILE_UPLOAD",
			"video_size":        size,
			"chunk_size":        size,
			"total_chunk_count": 1,
		},
	}

	publishID, uploadURL, err := p.initUpload(
		ctx,
		"/v2/post/publish/video/init/",
		req.AccessToken,
		initPayload,
	)
	if err != nil {
		return nil, err
	}

	if err := p.uploadSingleChunk(ctx, uploadURL, item.MimeType, reader, size); err != nil {
		return nil, err
	}

	return &PublishResult{
		ExternalPostID: publishID,
	}, nil
}

// publishPhotoCarousel publica carrossel/foto no TikTok via PULL_FROM_URL (JPEG/WebP em domínio verificado).
func (p *TikTokPublisher) publishPhotoCarousel(ctx context.Context, req PublishRequest) (*PublishResult, error) {
	urls := make([]string, 0, len(req.Items))
	for _, item := range req.Items {
		urls = append(urls, item.PublicURL)
	}

	privacy := req.TikTokPrivacy
	if privacy == "" {
		privacy = "PUBLIC_TO_EVERYONE"
	}

	postMode := "MEDIA_UPLOAD"
	if strings.EqualFold(req.TikTokMode, "direct") {
		postMode = "DIRECT_POST"
	}

	title := truncateRunes(req.Title, 90)
	if title == "" {
		title = truncateRunes(firstLineOrFallback(req.Caption, "Cosmic Aventura"), 90)
	}

	payload := map[string]any{
		"post_mode":  postMode,
		"media_type": "PHOTO",
		"post_info": map[string]any{
			"title":          title,
			"description":    truncateRunes(req.Caption, 4000),
			"privacy_level":  privacy,
			"auto_add_music": true,
		},
		"source_info": map[string]any{
			"source":            "PULL_FROM_URL",
			"photo_cover_index": 0,
			"photo_images":      urls,
		},
	}

	publishID, _, err := p.initUpload(
		ctx,
		"/v2/post/publish/content/init/",
		req.AccessToken,
		payload,
	)
	if err != nil {
		return nil, err
	}

	return &PublishResult{
		ExternalPostID: publishID,
	}, nil
}

func (p *TikTokPublisher) initUpload(
	ctx context.Context,
	path string,
	accessToken string,
	payload map[string]any,
) (string, string, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", "", err
	}

	endpoint := strings.TrimRight(p.BaseURL, "/") + path
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", "", err
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)
	httpReq.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := p.HTTPClient.Do(httpReq)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("TikTok %s retornou %d: %s", path, resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		Data struct {
			PublishID string `json:"publish_id"`
			UploadURL string `json:"upload_url"`
		} `json:"data"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", "", fmt.Errorf("erro ao ler resposta do TikTok: %w", err)
	}
	if parsed.Error.Code != "" && parsed.Error.Code != "ok" {
		return "", "", fmt.Errorf("erro TikTok (%s): %s", parsed.Error.Code, parsed.Error.Message)
	}

	return parsed.Data.PublishID, parsed.Data.UploadURL, nil
}

func (p *TikTokPublisher) uploadSingleChunk(
	ctx context.Context,
	uploadURL string,
	mimeType string,
	reader io.Reader,
	size int64,
) error {
	if uploadURL == "" {
		return errors.New("TikTok não retornou upload_url")
	}

	putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, reader)
	if err != nil {
		return err
	}
	putReq.ContentLength = size
	putReq.Header.Set("Content-Type", mimeType)
	putReq.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", size-1, size))

	resp, err := p.HTTPClient.Do(putReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("TikTok PUT chunk retornou %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max-3]) + "..."
}
