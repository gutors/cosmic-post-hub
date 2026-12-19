package ai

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

type AdaptedCopy struct {
	InstagramCaption   string `json:"instagram_caption"`
	TikTokCaption      string `json:"tiktok_caption"`
	YouTubeTitle       string `json:"youtube_title"`
	YouTubeDescription string `json:"youtube_description"`
	FacebookCaption    string `json:"facebook_caption"`
}

type AdaptInput struct {
	Briefing        string
	MediaType       string
	PresetName      string
	BrandVoice      string
	DefaultHashtags string
	Collaborators   []string
}

type GeminiClient struct {
	APIKey     string
	Model      string
	BaseURL    string
	HTTPClient *http.Client
}

func NewGeminiClient(apiKey string, model string) *GeminiClient {
	if model == "" {
		model = "gemini-2.5-flash"
	}
	return &GeminiClient{
		APIKey:     apiKey,
		Model:      model,
		BaseURL:    "https://generativelanguage.googleapis.com/v1beta",
		HTTPClient: &http.Client{Timeout: 45 * time.Second},
	}
}

func (c *GeminiClient) Adapt(ctx context.Context, in AdaptInput) (*AdaptedCopy, error) {
	if strings.TrimSpace(c.APIKey) == "" {
		return nil, errors.New("GEMINI_API_KEY não configurada no .env")
	}

	collabText := "nenhum"
	if len(in.Collaborators) > 0 {
		collabText = "@" + strings.Join(in.Collaborators, ", @")
	}

	prompt := fmt.Sprintf(`Você é especialista em social media para o ecossistema de viagens Cosmic Aventura.
Responda EXCLUSIVAMENTE com um JSON válido contendo as chaves:
"instagram_caption", "tiktok_caption", "youtube_title", "youtube_description", "facebook_caption".

Contexto do post:
- Tipo de mídia: %s
- Marca / Preset: %s
- Tom de voz: %s
- Collab no Instagram com: %s
- Hashtags sugeridas: %s
- Briefing / ideia do conteúdo: %s

Regras por rede (em português do Brasil):
1. instagram_caption: legenda envolvente, com gancho forte na 1ª linha, CTA natural para salvar/comentar e hashtags no final.
2. tiktok_caption: curta, direta, gancho curioso e 4 a 6 hashtags relevantes.
3. youtube_title: título chamativo otimizado para SEO (máximo 85 caracteres) com #shorts se for vídeo.
4. youtube_description: descrição clara (2 a 4 linhas) + CTA para se inscrever + hashtags.
5. facebook_caption: texto conversacional e amigável para o público do Facebook.`,
		in.MediaType,
		in.PresetName,
		in.BrandVoice,
		collabText,
		in.DefaultHashtags,
		in.Briefing,
	)

	reqBody := map[string]any{
		"contents": []map[string]any{
			{
				"parts": []map[string]string{
					{"text": prompt},
				},
			},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.7,
		},
	}
	rawBody, _ := json.Marshal(reqBody)

	endpoint := fmt.Sprintf(
		"%s/models/%s:generateContent?key=%s",
		strings.TrimRight(c.BaseURL, "/"),
		c.Model,
		c.APIKey,
	)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 32768))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Gemini API retornou %d: %s", resp.StatusCode, string(respBytes))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("erro ao ler resposta do Gemini: %w", err)
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return nil, errors.New("Gemini não retornou conteúdo")
	}

	jsonText := strings.TrimSpace(parsed.Candidates[0].Content.Parts[0].Text)
	jsonText = strings.TrimPrefix(jsonText, "```json")
	jsonText = strings.TrimPrefix(jsonText, "```")
	jsonText = strings.TrimSuffix(jsonText, "```")
	jsonText = strings.TrimSpace(jsonText)

	var adapted AdaptedCopy
	if err := json.Unmarshal([]byte(jsonText), &adapted); err != nil {
		return nil, fmt.Errorf("erro ao decodificar JSON gerado pelo Gemini: %w", err)
	}
	return &adapted, nil
}
