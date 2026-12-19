package web

import (
	"net/http"
	"strconv"
	"strings"

	"cosmic-post-hub/internal/db"
)

func (s *Server) handleAccountsPage(w http.ResponseWriter, r *http.Request) {
	accounts, _ := s.DB.ListSocialAccounts()
	presets, _ := s.DB.ListPresets()

	s.render(w, "accounts.html", map[string]any{
		"Title":            "Contas & Presets",
		"ActiveNav":        "accounts",
		"User":             currentUser(r),
		"Accounts":         accounts,
		"Presets":          presets,
		"StorageDriver":    s.Store.DriverName(),
		"MetaConfigured":   s.Cfg.MetaAppID != "" && s.Cfg.MetaAppSecret != "",
		"GoogleConfigured": s.Cfg.GoogleClientID != "" && s.Cfg.GoogleClientSecret != "",
		"TikTokConfigured": s.Cfg.TikTokClientKey != "" && s.Cfg.TikTokClientSecret != "",
		"OkMsg":            r.URL.Query().Get("ok"),
		"ErrMsg":           r.URL.Query().Get("error"),
	})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		_ = s.DB.DeleteSocialAccount(id)
	}
	http.Redirect(w, r, "/accounts?ok=Conta+desconectada", http.StatusSeeOther)
}

func (s *Server) handleUpdatePreset(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Redirect(w, r, "/accounts?error=Preset+inválido", http.StatusSeeOther)
		return
	}

	rawCollabs := strings.Split(r.FormValue("ig_collaborators"), ",")
	collabs := make([]string, 0, 3)
	for _, c := range rawCollabs {
		clean := strings.TrimSpace(strings.TrimPrefix(c, "@"))
		if clean != "" {
			collabs = append(collabs, clean)
		}
	}

	platforms := r.Form["platforms"]
	if len(platforms) == 0 {
		platforms = []string{"instagram", "tiktok", "youtube", "facebook"}
	}

	err = s.DB.UpdatePreset(db.BrandPreset{
		ID:              id,
		Name:            strings.TrimSpace(r.FormValue("name")),
		Description:     strings.TrimSpace(r.FormValue("description")),
		BrandVoice:      strings.TrimSpace(r.FormValue("brand_voice")),
		Platforms:       platforms,
		IGCollaborators: collabs,
		DefaultHashtags: strings.TrimSpace(r.FormValue("default_hashtags")),
	})
	if err != nil {
		http.Redirect(w, r, "/accounts?error=Erro+ao+salvar+preset", http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, "/accounts?ok=Preset+atualizado+com+sucesso", http.StatusSeeOther)
}
