package web

import (
	"context"
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"cosmic-post-hub/internal/ai"
	"cosmic-post-hub/internal/config"
	"cosmic-post-hub/internal/crypto"
	"cosmic-post-hub/internal/db"
	"cosmic-post-hub/internal/storage"
	"cosmic-post-hub/internal/worker"
)

//go:embed templates/*.html
var templatesFS embed.FS

type contextKey string

const userContextKey contextKey = "current_user"

type oauthStateEntry struct {
	CodeVerifier string
	ExpiresAt    time.Time
}

type Server struct {
	Cfg       *config.Config
	DB        *db.DB
	Store     storage.MediaStore
	Cipher    *crypto.Cipher
	AI        *ai.GeminiClient
	Scheduler *worker.Scheduler
	Templates map[string]*template.Template

	oauthMu     sync.Mutex
	oauthStates map[string]oauthStateEntry
}

func NewServer(
	cfg *config.Config,
	database *db.DB,
	store storage.MediaStore,
	cipher *crypto.Cipher,
	aiClient *ai.GeminiClient,
	scheduler *worker.Scheduler,
) (*Server, error) {
	funcMap := template.FuncMap{
		"join": strings.Join,
		"toJSON": func(v any) template.JS {
			b, _ := json.Marshal(v)
			return template.JS(b)
		},
		"platformLabel": func(p string) string {
			switch p {
			case "instagram":
				return "Instagram"
			case "tiktok":
				return "TikTok"
			case "youtube":
				return "YouTube"
			case "facebook":
				return "Facebook"
			default:
				return p
			}
		},
		"statusLabel": func(s string) string {
			switch s {
			case "published":
				return "Publicado"
			case "publishing":
				return "Publicando..."
			case "queued":
				return "Na fila"
			case "partial":
				return "Parcial"
			case "failed":
				return "Erro"
			default:
				return "Rascunho"
			}
		},
		"formatTime": func(t time.Time) string {
			return t.Local().Format("02/01/2006 15:04")
		},
	}

	pages := []string{
		"login.html",
		"composer.html",
		"accounts.html",
		"history.html",
	}

	parsed := make(map[string]*template.Template, len(pages))
	for _, page := range pages {
		tmpl, err := template.New("layout.html").Funcs(funcMap).ParseFS(
			templatesFS,
			"templates/layout.html",
			"templates/"+page,
		)
		if err != nil {
			return nil, err
		}
		parsed[page] = tmpl
	}

	return &Server{
		Cfg:         cfg,
		DB:          database,
		Store:       store,
		Cipher:      cipher,
		AI:          aiClient,
		Scheduler:   scheduler,
		Templates:   parsed,
		oauthStates: make(map[string]oauthStateEntry),
	}, nil
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// Rotas públicas
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLoginSubmit)
	mux.HandleFunc("POST /setup", s.handleInitialSetup)
	mux.HandleFunc("POST /logout", s.handleLogout)

	// Entrega assinada de mídia local para Meta / TikTok
	mux.HandleFunc("GET /media/{key...}", s.handleServeSignedMedia)

	// Rotas autenticadas
	mux.Handle("GET /{$}", s.requireAuth(http.HandlerFunc(s.handleComposerPage)))
	mux.Handle("POST /api/ai/adapt", s.requireAuth(http.HandlerFunc(s.handleAIAdapt)))
	mux.Handle("POST /api/posts", s.requireAuth(http.HandlerFunc(s.handleCreatePost)))
	mux.Handle("POST /api/targets/{id}/retry", s.requireAuth(http.HandlerFunc(s.handleRetryTarget)))
	mux.Handle("POST /api/targets/{id}/collab-ack", s.requireAuth(http.HandlerFunc(s.handleAckCollab)))

	mux.Handle("GET /history", s.requireAuth(http.HandlerFunc(s.handleHistoryPage)))
	mux.Handle("GET /accounts", s.requireAuth(http.HandlerFunc(s.handleAccountsPage)))
	mux.Handle("POST /accounts/{id}/delete", s.requireAuth(http.HandlerFunc(s.handleDeleteAccount)))
	mux.Handle("POST /presets/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdatePreset)))
	mux.Handle("POST /team/users", s.requireAuth(http.HandlerFunc(s.handleAddTeamUser)))

	// Fluxos OAuth
	mux.Handle("GET /oauth/meta/connect", s.requireAuth(http.HandlerFunc(s.handleMetaConnect)))
	mux.Handle("GET /oauth/meta/callback", s.requireAuth(http.HandlerFunc(s.handleMetaCallback)))
	mux.Handle("GET /oauth/youtube/connect", s.requireAuth(http.HandlerFunc(s.handleYouTubeConnect)))
	mux.Handle("GET /oauth/youtube/callback", s.requireAuth(http.HandlerFunc(s.handleYouTubeCallback)))
	mux.Handle("GET /oauth/tiktok/connect", s.requireAuth(http.HandlerFunc(s.handleTikTokConnect)))
	mux.Handle("GET /oauth/tiktok/callback", s.requireAuth(http.HandlerFunc(s.handleTikTokCallback)))

	return s.loggingMiddleware(mux)
}

func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if r.URL.Path != "/healthz" {
			log.Printf("%s %s (%s)", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
		}
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("cosmic_session")
		if err != nil || cookie.Value == "" {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		user, err := s.DB.GetUserBySession(crypto.SHA256Hex(cookie.Value))
		if err != nil || user == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		ctx := context.WithValue(r.Context(), userContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func currentUser(r *http.Request) *db.User {
	u, _ := r.Context().Value(userContextKey).(*db.User)
	return u
}

func (s *Server) render(w http.ResponseWriter, page string, data map[string]any) {
	tmpl, ok := s.Templates[page]
	if !ok {
		http.Error(w, "template não encontrado", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, "layout.html", data); err != nil {
		log.Printf("erro ao renderizar %s: %v", page, err)
	}
}

func (s *Server) handleServeSignedMedia(w http.ResponseWriter, r *http.Request) {
	rawKey := r.PathValue("key")
	key, err := url.PathUnescape(rawKey)
	if err != nil || key == "" {
		http.Error(w, "chave inválida", http.StatusBadRequest)
		return
	}

	token := r.URL.Query().Get("token")
	if !crypto.VerifyMediaToken(s.Cfg.MediaSigningSecret, key, token, time.Now()) {
		http.Error(w, "link expirado ou assinatura inválida", http.StatusForbidden)
		return
	}

	reader, _, err := s.Store.Open(r.Context(), key)
	if err != nil {
		http.Error(w, "arquivo não encontrado", http.StatusNotFound)
		return
	}
	defer reader.Close()

	if rs, ok := reader.(io.ReadSeeker); ok {
		http.ServeContent(w, r, key, time.Now(), rs)
		return
	}
	_, _ = io.Copy(w, reader)
}

func (s *Server) saveOAuthState(state string, verifier string) {
	s.oauthMu.Lock()
	defer s.oauthMu.Unlock()
	s.oauthStates[state] = oauthStateEntry{
		CodeVerifier: verifier,
		ExpiresAt:    time.Now().Add(15 * time.Minute),
	}
}

func (s *Server) popOAuthState(state string) (oauthStateEntry, bool) {
	s.oauthMu.Lock()
	defer s.oauthMu.Unlock()
	entry, ok := s.oauthStates[state]
	delete(s.oauthStates, state)
	if !ok || time.Now().After(entry.ExpiresAt) {
		return oauthStateEntry{}, false
	}
	return entry, true
}
