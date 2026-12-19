package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cosmic-post-hub/internal/crypto"
	"cosmic-post-hub/internal/db"
)

// ==================== META (INSTAGRAM + FACEBOOK) ====================

func (s *Server) handleMetaConnect(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.MetaAppID == "" || s.Cfg.MetaAppSecret == "" {
		http.Redirect(w, r, "/accounts?error=Configure+META_APP_ID+e+META_APP_SECRET+no+.env", http.StatusSeeOther)
		return
	}

	state, _ := crypto.RandomHex(16)
	s.saveOAuthState(state, "")

	redirectURI := s.Cfg.BaseURL + "/oauth/meta/callback"
	scopes := strings.Join([]string{
		"instagram_basic",
		"instagram_content_publish",
		"pages_show_list",
		"pages_read_engagement",
		"pages_manage_posts",
	}, ",")

	authURL := fmt.Sprintf(
		"https://www.facebook.com/v22.0/dialog/oauth?client_id=%s&redirect_uri=%s&state=%s&scope=%s",
		url.QueryEscape(s.Cfg.MetaAppID),
		url.QueryEscape(redirectURI),
		url.QueryEscape(state),
		url.QueryEscape(scopes),
	)
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

func (s *Server) handleMetaCallback(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.popOAuthState(r.URL.Query().Get("state")); !ok {
		http.Redirect(w, r, "/accounts?error=Estado+OAuth+Meta+inválido+ou+expirado", http.StatusSeeOther)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Redirect(w, r, "/accounts?error=Autorização+Meta+cancelada", http.StatusSeeOther)
		return
	}

	redirectURI := s.Cfg.BaseURL + "/oauth/meta/callback"
	tokenURL := fmt.Sprintf(
		"https://graph.facebook.com/v22.0/oauth/access_token?client_id=%s&redirect_uri=%s&client_secret=%s&code=%s",
		url.QueryEscape(s.Cfg.MetaAppID),
		url.QueryEscape(redirectURI),
		url.QueryEscape(s.Cfg.MetaAppSecret),
		url.QueryEscape(code),
	)

	shortToken, err := fetchMetaToken(tokenURL)
	if err != nil {
		http.Redirect(w, r, "/accounts?error="+url.QueryEscape("Meta OAuth: "+err.Error()), http.StatusSeeOther)
		return
	}

	// Troca por long-lived user token (60 dias)
	longURL := fmt.Sprintf(
		"https://graph.facebook.com/v22.0/oauth/access_token?grant_type=fb_exchange_token&client_id=%s&client_secret=%s&fb_exchange_token=%s",
		url.QueryEscape(s.Cfg.MetaAppID),
		url.QueryEscape(s.Cfg.MetaAppSecret),
		url.QueryEscape(shortToken),
	)
	longToken, err := fetchMetaToken(longURL)
	if err != nil {
		longToken = shortToken
	}

	// Busca Páginas do Facebook + contas de Instagram Profissionais vinculadas
	pagesURL := fmt.Sprintf(
		"https://graph.facebook.com/v22.0/me/accounts?fields=id,name,access_token,instagram_business_account{id,username,name}&access_token=%s",
		url.QueryEscape(longToken),
	)
	resp, err := http.Get(pagesURL)
	if err != nil {
		http.Redirect(w, r, "/accounts?error=Erro+ao+consultar+páginas+Meta", http.StatusSeeOther)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 65536))
	var parsed struct {
		Data []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			AccessToken string `json:"access_token"`
			IGAccount   *struct {
				ID       string `json:"id"`
				Username string `json:"username"`
				Name     string `json:"name"`
			} `json:"instagram_business_account"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		http.Redirect(w, r, "/accounts?error=Erro+ao+ler+contas+Meta", http.StatusSeeOther)
		return
	}

	connected := 0
	for _, page := range parsed.Data {
		if page.ID != "" && page.AccessToken != "" {
			encPageToken, _ := s.Cipher.Encrypt(page.AccessToken)
			_ = s.DB.UpsertSocialAccount(db.SocialAccount{
				Platform:       "facebook",
				BrandName:      page.Name,
				Handle:         page.Name,
				ExternalID:     page.ID,
				AccessTokenEnc: encPageToken,
				MetadataJSON:   `{"token_type":"page_never_expires"}`,
			})
			connected++
		}

		if page.IGAccount != nil && page.IGAccount.ID != "" {
			encUserToken, _ := s.Cipher.Encrypt(longToken)
			handle := page.IGAccount.Username
			if handle == "" {
				handle = page.IGAccount.Name
			}
			_ = s.DB.UpsertSocialAccount(db.SocialAccount{
				Platform:       "instagram",
				BrandName:      page.IGAccount.Name,
				Handle:         "@" + strings.TrimPrefix(handle, "@"),
				ExternalID:     page.IGAccount.ID,
				AccessTokenEnc: encUserToken,
				ExpiresAt:      sql.NullTime{Time: time.Now().Add(60 * 24 * time.Hour), Valid: true},
				MetadataJSON:   fmt.Sprintf(`{"facebook_page_id":%q}`, page.ID),
			})
			connected++
		}
	}

	http.Redirect(
		w,
		r,
		fmt.Sprintf("/accounts?ok=%d+contas+Meta+(Instagram/Facebook)+conectadas", connected),
		http.StatusSeeOther,
	)
}

func fetchMetaToken(endpoint string) (string, error) {
	resp, err := http.Get(endpoint)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
	}
	var parsed struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.AccessToken == "" {
		return "", fmt.Errorf("token ausente na resposta")
	}
	return parsed.AccessToken, nil
}

// ==================== GOOGLE / YOUTUBE ====================

func (s *Server) handleYouTubeConnect(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.GoogleClientID == "" || s.Cfg.GoogleClientSecret == "" {
		http.Redirect(w, r, "/accounts?error=Configure+GOOGLE_CLIENT_ID+e+GOOGLE_CLIENT_SECRET+no+.env", http.StatusSeeOther)
		return
	}

	state, _ := crypto.RandomHex(16)
	s.saveOAuthState(state, "")

	redirectURI := s.Cfg.BaseURL + "/oauth/youtube/callback"
	scope := "https://www.googleapis.com/auth/youtube.upload https://www.googleapis.com/auth/youtube.readonly"

	authURL := fmt.Sprintf(
		"https://accounts.google.com/o/oauth2/v2/auth?client_id=%s&redirect_uri=%s&response_type=code&scope=%s&access_type=offline&prompt=consent&state=%s",
		url.QueryEscape(s.Cfg.GoogleClientID),
		url.QueryEscape(redirectURI),
		url.QueryEscape(scope),
		url.QueryEscape(state),
	)
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

func (s *Server) handleYouTubeCallback(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.popOAuthState(r.URL.Query().Get("state")); !ok {
		http.Redirect(w, r, "/accounts?error=Estado+OAuth+YouTube+inválido", http.StatusSeeOther)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Redirect(w, r, "/accounts?error=Autorização+YouTube+cancelada", http.StatusSeeOther)
		return
	}

	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", s.Cfg.GoogleClientID)
	form.Set("client_secret", s.Cfg.GoogleClientSecret)
	form.Set("redirect_uri", s.Cfg.BaseURL+"/oauth/youtube/callback")
	form.Set("grant_type", "authorization_code")

	resp, err := http.PostForm("https://oauth2.googleapis.com/token", form)
	if err != nil {
		http.Redirect(w, r, "/accounts?error=Erro+ao+trocar+código+YouTube", http.StatusSeeOther)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil || tokenResp.AccessToken == "" {
		http.Redirect(w, r, "/accounts?error=Falha+ao+obter+token+YouTube", http.StatusSeeOther)
		return
	}

	channelID := "youtube-channel"
	channelTitle := "Canal YouTube"
	chReq, _ := http.NewRequest(
		http.MethodGet,
		"https://www.googleapis.com/youtube/v3/channels?part=snippet&mine=true",
		nil,
	)
	chReq.Header.Set("Authorization", "Bearer "+tokenResp.AccessToken)
	if chResp, err := http.DefaultClient.Do(chReq); err == nil {
		chBody, _ := io.ReadAll(io.LimitReader(chResp.Body, 16384))
		_ = chResp.Body.Close()
		var chParsed struct {
			Items []struct {
				ID      string `json:"id"`
				Snippet struct {
					Title     string `json:"title"`
					CustomURL string `json:"customUrl"`
				} `json:"snippet"`
			} `json:"items"`
		}
		if json.Unmarshal(chBody, &chParsed) == nil && len(chParsed.Items) > 0 {
			channelID = chParsed.Items[0].ID
			channelTitle = chParsed.Items[0].Snippet.Title
		}
	}

	encAccess, _ := s.Cipher.Encrypt(tokenResp.AccessToken)
	encRefresh, _ := s.Cipher.Encrypt(tokenResp.RefreshToken)
	_ = s.DB.UpsertSocialAccount(db.SocialAccount{
		Platform:        "youtube",
		BrandName:       channelTitle,
		Handle:          channelTitle,
		ExternalID:      channelID,
		AccessTokenEnc:  encAccess,
		RefreshTokenEnc: encRefresh,
		ExpiresAt:       sql.NullTime{Time: time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second), Valid: tokenResp.ExpiresIn > 0},
		MetadataJSON:    `{}`,
	})

	http.Redirect(w, r, "/accounts?ok=YouTube+conectado+com+sucesso", http.StatusSeeOther)
}

// ==================== TIKTOK (OAUTH 2.0 + PKCE) ====================

func (s *Server) handleTikTokConnect(w http.ResponseWriter, r *http.Request) {
	if s.Cfg.TikTokClientKey == "" || s.Cfg.TikTokClientSecret == "" {
		http.Redirect(w, r, "/accounts?error=Configure+TIKTOK_CLIENT_KEY+e+TIKTOK_CLIENT_SECRET+no+.env", http.StatusSeeOther)
		return
	}

	state, _ := crypto.RandomHex(16)
	verifier, _ := crypto.RandomHex(32)
	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	s.saveOAuthState(state, verifier)

	redirectURI := s.Cfg.BaseURL + "/oauth/tiktok/callback"
	scopes := "user.info.basic,video.upload,video.publish"

	authURL := fmt.Sprintf(
		"https://www.tiktok.com/v2/auth/authorize/?client_key=%s&scope=%s&response_type=code&redirect_uri=%s&state=%s&code_challenge=%s&code_challenge_method=S256",
		url.QueryEscape(s.Cfg.TikTokClientKey),
		url.QueryEscape(scopes),
		url.QueryEscape(redirectURI),
		url.QueryEscape(state),
		url.QueryEscape(challenge),
	)
	http.Redirect(w, r, authURL, http.StatusSeeOther)
}

func (s *Server) handleTikTokCallback(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.popOAuthState(r.URL.Query().Get("state"))
	if !ok {
		http.Redirect(w, r, "/accounts?error=Estado+OAuth+TikTok+inválido", http.StatusSeeOther)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		http.Redirect(w, r, "/accounts?error=Autorização+TikTok+cancelada", http.StatusSeeOther)
		return
	}

	form := url.Values{}
	form.Set("client_key", s.Cfg.TikTokClientKey)
	form.Set("client_secret", s.Cfg.TikTokClientSecret)
	form.Set("code", code)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", s.Cfg.BaseURL+"/oauth/tiktok/callback")
	form.Set("code_verifier", entry.CodeVerifier)

	resp, err := http.PostForm("https://open.tiktokapis.com/v2/oauth/token/", form)
	if err != nil {
		http.Redirect(w, r, "/accounts?error=Erro+ao+trocar+código+TikTok", http.StatusSeeOther)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var parsed struct {
		OpenID       string `json:"open_id"`
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.AccessToken == "" {
		http.Redirect(w, r, "/accounts?error=Falha+ao+obter+token+TikTok", http.StatusSeeOther)
		return
	}

	encAccess, _ := s.Cipher.Encrypt(parsed.AccessToken)
	encRefresh, _ := s.Cipher.Encrypt(parsed.RefreshToken)
	_ = s.DB.UpsertSocialAccount(db.SocialAccount{
		Platform:        "tiktok",
		BrandName:       "Cosmic Aventura TikTok",
		Handle:          "@cosmicaventura",
		ExternalID:      parsed.OpenID,
		AccessTokenEnc:  encAccess,
		RefreshTokenEnc: encRefresh,
		ExpiresAt:       sql.NullTime{Time: time.Now().Add(time.Duration(parsed.ExpiresIn) * time.Second), Valid: parsed.ExpiresIn > 0},
		MetadataJSON:    `{}`,
	})

	http.Redirect(w, r, "/accounts?ok=TikTok+conectado+com+sucesso", http.StatusSeeOther)
}
