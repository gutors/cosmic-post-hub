package web

import (
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"cosmic-post-hub/internal/crypto"
)

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	count, _ := s.DB.CountUsers()
	s.render(w, "login.html", map[string]any{
		"Title":      "Entrar",
		"NeedsSetup": count == 0,
		"Error":      r.URL.Query().Get("error"),
		"HideNav":    true,
	})
}

func (s *Server) handleInitialSetup(w http.ResponseWriter, r *http.Request) {
	count, err := s.DB.CountUsers()
	if err != nil || count > 0 {
		http.Redirect(w, r, "/login?error=Setup+inicial+já+foi+concluído", http.StatusSeeOther)
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	password := r.FormValue("password")

	if name == "" || email == "" || len(password) < 6 {
		http.Redirect(w, r, "/login?error=Preencha+nome,+e-mail+e+senha+(mín.+6+caracteres)", http.StatusSeeOther)
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "erro interno", http.StatusInternalServerError)
		return
	}

	userID, err := s.DB.CreateUser(name, email, string(hash))
	if err != nil {
		http.Redirect(w, r, "/login?error=Não+foi+possível+criar+usuário", http.StatusSeeOther)
		return
	}

	s.setSessionCookie(w, userID)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	password := r.FormValue("password")

	user, err := s.DB.GetUserByEmail(email)
	if err != nil || user == nil {
		http.Redirect(w, r, "/login?error=E-mail+ou+senha+inválidos", http.StatusSeeOther)
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		http.Redirect(w, r, "/login?error=E-mail+ou+senha+inválidos", http.StatusSeeOther)
		return
	}

	s.setSessionCookie(w, user.ID)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("cosmic_session"); err == nil && cookie.Value != "" {
		_ = s.DB.DeleteSession(crypto.SHA256Hex(cookie.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "cosmic_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Cfg.IsProduction(),
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleAddTeamUser(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	password := r.FormValue("password")

	if name == "" || email == "" || len(password) < 6 {
		http.Redirect(w, r, "/accounts?error=Preencha+nome,+e-mail+e+senha+(mín.+6+caracteres)", http.StatusSeeOther)
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Redirect(w, r, "/accounts?error=Erro+ao+criptografar+senha", http.StatusSeeOther)
		return
	}

	if _, err := s.DB.CreateUser(name, email, string(hash)); err != nil {
		http.Redirect(w, r, "/accounts?error=E-mail+já+cadastrado", http.StatusSeeOther)
		return
	}

	http.Redirect(w, r, "/accounts?ok=Usuário+adicionado+com+sucesso", http.StatusSeeOther)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, userID int64) {
	rawToken, err := crypto.RandomHex(32)
	if err != nil {
		return
	}
	expiresAt := time.Now().Add(30 * 24 * time.Hour)
	_ = s.DB.CreateSession(userID, crypto.SHA256Hex(rawToken), expiresAt)

	http.SetCookie(w, &http.Cookie{
		Name:     "cosmic_session",
		Value:    rawToken,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.Cfg.IsProduction(),
	})
}
