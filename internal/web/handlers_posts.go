package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cosmic-post-hub/internal/ai"
	"cosmic-post-hub/internal/crypto"
	"cosmic-post-hub/internal/media"
)

func (s *Server) handleComposerPage(w http.ResponseWriter, r *http.Request) {
	presets, _ := s.DB.ListPresets()
	accounts, _ := s.DB.ListSocialAccounts()

	connectedPlatforms := map[string]bool{}
	for _, a := range accounts {
		connectedPlatforms[a.Platform] = true
	}

	s.render(w, "composer.html", map[string]any{
		"Title":              "Novo Post",
		"ActiveNav":          "composer",
		"User":               currentUser(r),
		"Presets":            presets,
		"Accounts":           accounts,
		"ConnectedPlatforms": connectedPlatforms,
		"StorageDriver":      s.Store.DriverName(),
		"GeminiEnabled":      strings.TrimSpace(s.Cfg.GeminiAPIKey) != "",
	})
}

func (s *Server) handleAIAdapt(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Briefing      string   `json:"briefing"`
		MediaType     string   `json:"media_type"`
		PresetSlug    string   `json:"preset_slug"`
		Collaborators []string `json:"collaborators"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}

	if strings.TrimSpace(req.Briefing) == "" {
		http.Error(w, "Escreva um briefing curto antes de pedir adaptação para a IA", http.StatusBadRequest)
		return
	}

	presetName := "Cosmic Aventura"
	brandVoice := "Autêntico, envolvente e prático sobre viagens."
	hashtags := "#cosmicaventura #viagem"
	if req.PresetSlug != "" {
		if p, err := s.DB.GetPresetBySlug(req.PresetSlug); err == nil && p != nil {
			presetName = p.Name
			brandVoice = p.BrandVoice
			hashtags = p.DefaultHashtags
		}
	}

	adapted, err := s.AI.Adapt(r.Context(), ai.AdaptInput{
		Briefing:        req.Briefing,
		MediaType:       req.MediaType,
		PresetName:      presetName,
		BrandVoice:      brandVoice,
		DefaultHashtags: hashtags,
		Collaborators:   req.Collaborators,
	})
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(adapted)
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	// Permite uploads grandes mantendo memória enxuta (32 MB em buffer, restante em arquivo temporário)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Redirect(w, r, "/?error=Erro+ao+receber+arquivos+do+formulário", http.StatusSeeOther)
		return
	}

	user := currentUser(r)
	mediaType := r.FormValue("media_type")
	if mediaType != "video" && mediaType != "carousel" && mediaType != "image" {
		mediaType = "video"
	}

	briefing := strings.TrimSpace(r.FormValue("briefing"))
	presetSlug := strings.TrimSpace(r.FormValue("preset_slug"))
	selectedPlatforms := r.Form["platforms"]
	if len(selectedPlatforms) == 0 {
		http.Redirect(w, r, "/?error=Selecione+pelo+menos+uma+rede+social", http.StatusSeeOther)
		return
	}

	files := r.MultipartForm.File["media_files"]
	if len(files) == 0 {
		http.Redirect(w, r, "/?error=Envie+pelo+menos+um+vídeo+ou+imagem", http.StatusSeeOther)
		return
	}

	var scheduledAt sql.NullTime
	if rawSched := strings.TrimSpace(r.FormValue("scheduled_at")); rawSched != "" {
		if parsed, err := time.ParseInLocation("2006-01-02T15:04", rawSched, time.Local); err == nil {
			scheduledAt = sql.NullTime{Time: parsed.UTC(), Valid: true}
		}
	}

	res, err := s.DB.Conn.Exec(
		`INSERT INTO posts (user_id, media_type, briefing, preset_slug, scheduled_at, status)
		VALUES (?, ?, ?, ?, ?, 'queued')`,
		user.ID,
		mediaType,
		briefing,
		presetSlug,
		scheduledAt,
	)
	if err != nil {
		http.Error(w, "erro ao salvar post", http.StatusInternalServerError)
		return
	}
	postID, _ := res.LastInsertId()

	// Salva cada arquivo de mídia no MediaStore (Local ou Cloudflare R2)
	for idx, fh := range files {
		src, err := fh.Open()
		if err != nil {
			continue
		}

		mimeType := fh.Header.Get("Content-Type")
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		origName := fh.Filename
		randID, _ := crypto.RandomHex(8)
		ext := strings.ToLower(filepath.Ext(origName))
		if ext == "" {
			ext = ".bin"
		}

		var written int64
		var storageKey string

		// Se for PNG em carrossel/imagem, converte para JPEG para compatibilidade total com TikTok/Instagram
		if strings.EqualFold(mimeType, "image/png") || ext == ".png" {
			jpgBytes, newMime, newName, convErr := media.EnsureJPEGIfPNG(src, mimeType, origName)
			_ = src.Close()
			if convErr == nil {
				mimeType = newMime
				origName = newName
				ext = ".jpg"
				storageKey = fmt.Sprintf("post_%d/%d_%s%s", postID, idx, randID, ext)
				written, err = s.Store.Save(
					r.Context(),
					storageKey,
					bytes.NewReader(jpgBytes),
					int64(len(jpgBytes)),
					mimeType,
				)
			} else {
				err = convErr
			}
		} else {
			storageKey = fmt.Sprintf("post_%d/%d_%s%s", postID, idx, randID, ext)
			written, err = s.Store.Save(r.Context(), storageKey, src, fh.Size, mimeType)
			_ = src.Close()
		}

		if err != nil {
			continue
		}

		_, _ = s.DB.Conn.Exec(
			`INSERT INTO media_assets (post_id, storage_driver, storage_key, original_name, mime_type, size_bytes, sort_order)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			postID,
			s.Store.DriverName(),
			storageKey,
			origName,
			mimeType,
			written,
			idx,
		)
	}

	// Parse colaboradores do Instagram (separados por vírgula)
	rawCollabs := strings.Split(r.FormValue("ig_collaborators"), ",")
	collabs := make([]string, 0, 3)
	for _, c := range rawCollabs {
		clean := strings.TrimSpace(strings.TrimPrefix(c, "@"))
		if clean != "" {
			collabs = append(collabs, clean)
		}
	}
	collabsJSON, _ := json.Marshal(collabs)

	tiktokMode := r.FormValue("tiktok_mode")
	if tiktokMode != "direct" {
		tiktokMode = "inbox"
	}
	tiktokPrivacy := r.FormValue("tiktok_privacy")
	if tiktokPrivacy == "" {
		tiktokPrivacy = "PUBLIC_TO_EVERYONE"
	}

	for _, plat := range selectedPlatforms {
		caption := strings.TrimSpace(r.FormValue("caption_" + plat))
		if caption == "" {
			caption = briefing
		}
		title := ""
		if plat == "youtube" {
			title = strings.TrimSpace(r.FormValue("title_youtube"))
		}

		var accountID sql.NullInt64
		if acc, err := s.DB.GetActiveAccountByPlatform(plat); err == nil && acc != nil {
			accountID = sql.NullInt64{Int64: acc.ID, Valid: true}
		}

		targetCollabs := "[]"
		if plat == "instagram" {
			targetCollabs = string(collabsJSON)
		}

		_, _ = s.DB.Conn.Exec(
			`INSERT INTO post_targets
			(post_id, account_id, platform, title, caption, collaborators_json, tiktok_mode, tiktok_privacy, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'queued')`,
			postID,
			accountID,
			plat,
			title,
			caption,
			targetCollabs,
			tiktokMode,
			tiktokPrivacy,
		)
	}

	if !scheduledAt.Valid {
		s.Scheduler.Trigger()
	}

	http.Redirect(w, r, "/history?ok=Post+enviado+para+a+fila+de+publicação!", http.StatusSeeOther)
}

func (s *Server) handleHistoryPage(w http.ResponseWriter, r *http.Request) {
	posts, _ := s.DB.ListPostsWithDetails(30)
	s.render(w, "history.html", map[string]any{
		"Title":     "Histórico & Fila",
		"ActiveNav": "history",
		"User":      currentUser(r),
		"Posts":     posts,
		"OkMsg":     r.URL.Query().Get("ok"),
		"ErrMsg":    r.URL.Query().Get("error"),
	})
}

func (s *Server) handleRetryTarget(w http.ResponseWriter, r *http.Request) {
	targetID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, "/history?error=ID+inválido", http.StatusSeeOther)
		return
	}

	var postID int64
	if err := s.DB.Conn.QueryRow(`SELECT post_id FROM post_targets WHERE id = ?`, targetID).Scan(&postID); err != nil {
		http.Redirect(w, r, "/history?error=Destino+não+encontrado", http.StatusSeeOther)
		return
	}

	_, _ = s.DB.Conn.Exec(
		`UPDATE post_targets SET status = 'queued', error_message = '', updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		targetID,
	)
	_, _ = s.DB.Conn.Exec(
		`UPDATE posts SET status = 'queued', updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		postID,
	)

	s.Scheduler.Trigger()
	http.Redirect(w, r, "/history?ok=Reenvio+colocado+na+fila", http.StatusSeeOther)
}

func (s *Server) handleAckCollab(w http.ResponseWriter, r *http.Request) {
	targetID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		_, _ = s.DB.Conn.Exec(
			`UPDATE post_targets SET collab_pending = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
			targetID,
		)
	}
	http.Redirect(w, r, "/history?ok=Collab+marcado+como+aceito", http.StatusSeeOther)
}
