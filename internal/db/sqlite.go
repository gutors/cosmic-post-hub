package db

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/001_init.sql
var initialSchema string

type DB struct {
	Conn *sql.DB
}

type User struct {
	ID           int64
	Name         string
	Email        string
	PasswordHash string
	CreatedAt    time.Time
}

type SocialAccount struct {
	ID              int64
	Platform        string
	BrandName       string
	Handle          string
	ExternalID      string
	AccessTokenEnc  string
	RefreshTokenEnc string
	ExpiresAt       sql.NullTime
	MetadataJSON    string
	IsActive        bool
	UpdatedAt       time.Time
}

type BrandPreset struct {
	ID              int64
	Slug            string
	Name            string
	Description     string
	BrandVoice      string
	Platforms       []string
	IGCollaborators []string
	DefaultHashtags string
}

type Post struct {
	ID          int64
	UserID      int64
	MediaType   string
	Briefing    string
	PresetSlug  string
	ScheduledAt sql.NullTime
	Status      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Assets      []MediaAsset
	Targets     []PostTarget
}

type MediaAsset struct {
	ID            int64
	PostID        int64
	StorageDriver string
	StorageKey    string
	OriginalName  string
	MimeType      string
	SizeBytes     int64
	SortOrder     int
	CleanedUp     bool
	CleanupAfter  sql.NullTime
}

type PostTarget struct {
	ID             int64
	PostID         int64
	AccountID      sql.NullInt64
	Platform       string
	Title          string
	Caption        string
	Collaborators  []string
	TikTokMode     string
	TikTokPrivacy  string
	Status         string
	ExternalPostID string
	ExternalURL    string
	CollabPending  bool
	ErrorMessage   string
	Attempts       int
	PublishedAt    sql.NullTime
}

func Open(dbPath string) (*DB, error) {
	if dbPath != ":memory:" {
		dir := filepath.Dir(dbPath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("erro ao criar diretório do banco: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = fmt.Sprintf(
			"file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)",
			dbPath,
		)
	}

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("erro ao abrir SQLite: %w", err)
	}

	// SQLite WAL trabalha melhor com 1 writer dedicado + leituras rápidas
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("erro ao conectar ao SQLite: %w", err)
	}

	if dbPath == ":memory:" {
		_, _ = conn.Exec("PRAGMA foreign_keys = ON;")
	}

	d := &DB{Conn: conn}
	if err := d.Migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	if err := d.SeedDefaultPresets(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	return d, nil
}

func (d *DB) Close() error {
	return d.Conn.Close()
}

func (d *DB) Migrate() error {
	if _, err := d.Conn.Exec(initialSchema); err != nil {
		return fmt.Errorf("erro ao aplicar migration inicial: %w", err)
	}
	return nil
}

func (d *DB) SeedDefaultPresets() error {
	defaults := []struct {
		slug          string
		name          string
		description   string
		brandVoice    string
		platforms     string
		collaborators string
		hashtags      string
	}{
		{
			slug:          "maragogi",
			name:          "Maragogi / Praias NE",
			description:   "Cosmic Aventura (IG + TikTok + YouTube + FB) + Collab @tudosobremaragogi",
			brandVoice:    "Alegre, inspirador, dicas práticas de praias, piscinas naturais, passeios e gastronomia em Maragogi e Nordeste.",
			platforms:     `["instagram","tiktok","youtube","facebook"]`,
			collaborators: `["tudosobremaragogi"]`,
			hashtags:      "#maragogi #tudosobremaragogi #cosmicaventura #nordeste #alagoas #viagem",
		},
		{
			slug:          "vietna",
			name:          "Vietnã",
			description:   "Cosmic Aventura (IG + TikTok + YouTube + FB) + Collab @brasileirosnovietna",
			brandVoice:    "Curioso, autêntico e informativo sobre cultura, custos, roteiros e curiosidades para brasileiros no Vietnã e Sudeste Asiático.",
			platforms:     `["instagram","tiktok","youtube","facebook"]`,
			collaborators: `["brasileirosnovietna"]`,
			hashtags:      "#vietna #brasileirosnovietna #cosmicaventura #asia #viageminternacional",
		},
		{
			slug:          "travel",
			name:          "Agência / Pacotes Travel",
			description:   "Cosmic Aventura (IG + TikTok + YouTube + FB) + Collab @cosmicaventuratravel",
			brandVoice:    "Confiável, consultivo e convidativo focado em notícias de viagem, oportunidades e pacotes exclusivos da Cosmic Aventura Travel com chamada para ação.",
			platforms:     `["instagram","tiktok","youtube","facebook"]`,
			collaborators: `["cosmicaventuratravel"]`,
			hashtags:      "#cosmicaventuratravel #cosmicaventura #agenciadeviagens #pacotesdeviagem #viajar",
		},
		{
			slug:          "cosmic",
			name:          "Só Cosmic Aventura",
			description:   "Publicação apenas nos canais Cosmic Aventura (IG + TikTok + YouTube + FB), sem collab.",
			brandVoice:    "Leve, aventureiro e próximo do público, compartilhando experiências reais de viagem do casal Cosmic Aventura.",
			platforms:     `["instagram","tiktok","youtube","facebook"]`,
			collaborators: `[]`,
			hashtags:      "#cosmicaventura #viagem #destinos #aventura",
		},
	}

	for _, p := range defaults {
		_, err := d.Conn.Exec(
			`INSERT OR IGNORE INTO brand_presets
			(slug, name, description, brand_voice, platforms_json, ig_collaborators_json, default_hashtags)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.slug,
			p.name,
			p.description,
			p.brandVoice,
			p.platforms,
			p.collaborators,
			p.hashtags,
		)
		if err != nil {
			return fmt.Errorf("erro ao semear preset %s: %w", p.slug, err)
		}
	}

	return nil
}

func (d *DB) ListPresets() ([]BrandPreset, error) {
	rows, err := d.Conn.Query(
		`SELECT id, slug, name, description, brand_voice, platforms_json, ig_collaborators_json, default_hashtags
		FROM brand_presets
		ORDER BY id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []BrandPreset
	for rows.Next() {
		var p BrandPreset
		var platJSON, collabJSON string
		err := rows.Scan(
			&p.ID,
			&p.Slug,
			&p.Name,
			&p.Description,
			&p.BrandVoice,
			&platJSON,
			&collabJSON,
			&p.DefaultHashtags,
		)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(platJSON), &p.Platforms)
		_ = json.Unmarshal([]byte(collabJSON), &p.IGCollaborators)
		list = append(list, p)
	}
	return list, rows.Err()
}

func (d *DB) GetPresetBySlug(slug string) (*BrandPreset, error) {
	var p BrandPreset
	var platJSON, collabJSON string
	err := d.Conn.QueryRow(
		`SELECT id, slug, name, description, brand_voice, platforms_json, ig_collaborators_json, default_hashtags
		FROM brand_presets
		WHERE slug = ?`,
		slug,
	).Scan(
		&p.ID,
		&p.Slug,
		&p.Name,
		&p.Description,
		&p.BrandVoice,
		&platJSON,
		&collabJSON,
		&p.DefaultHashtags,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(platJSON), &p.Platforms)
	_ = json.Unmarshal([]byte(collabJSON), &p.IGCollaborators)
	return &p, nil
}

func (d *DB) UpdatePreset(p BrandPreset) error {
	platJSON, _ := json.Marshal(p.Platforms)
	collabJSON, _ := json.Marshal(p.IGCollaborators)
	_, err := d.Conn.Exec(
		`UPDATE brand_presets
		SET name = ?, description = ?, brand_voice = ?, platforms_json = ?, ig_collaborators_json = ?, default_hashtags = ?
		WHERE id = ?`,
		p.Name,
		p.Description,
		p.BrandVoice,
		string(platJSON),
		string(collabJSON),
		p.DefaultHashtags,
		p.ID,
	)
	return err
}

func (d *DB) ListSocialAccounts() ([]SocialAccount, error) {
	rows, err := d.Conn.Query(
		`SELECT id, platform, brand_name, handle, external_id, access_token_enc, refresh_token_enc, expires_at, metadata_json, is_active, updated_at
		FROM social_accounts
		WHERE is_active = 1
		ORDER BY platform ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var accounts []SocialAccount
	for rows.Next() {
		var a SocialAccount
		var activeInt int
		err := rows.Scan(
			&a.ID,
			&a.Platform,
			&a.BrandName,
			&a.Handle,
			&a.ExternalID,
			&a.AccessTokenEnc,
			&a.RefreshTokenEnc,
			&a.ExpiresAt,
			&a.MetadataJSON,
			&activeInt,
			&a.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		a.IsActive = activeInt == 1
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}

func (d *DB) UpsertSocialAccount(a SocialAccount) error {
	_, err := d.Conn.Exec(
		`INSERT INTO social_accounts
		(platform, brand_name, handle, external_id, access_token_enc, refresh_token_enc, expires_at, metadata_json, is_active, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, CURRENT_TIMESTAMP)
		ON CONFLICT(platform, external_id) DO UPDATE SET
			brand_name = excluded.brand_name,
			handle = excluded.handle,
			access_token_enc = excluded.access_token_enc,
			refresh_token_enc = CASE WHEN excluded.refresh_token_enc != '' THEN excluded.refresh_token_enc ELSE social_accounts.refresh_token_enc END,
			expires_at = excluded.expires_at,
			metadata_json = excluded.metadata_json,
			is_active = 1,
			updated_at = CURRENT_TIMESTAMP`,
		a.Platform,
		a.BrandName,
		a.Handle,
		a.ExternalID,
		a.AccessTokenEnc,
		a.RefreshTokenEnc,
		a.ExpiresAt,
		a.MetadataJSON,
	)
	return err
}

func (d *DB) GetSocialAccountByID(id int64) (*SocialAccount, error) {
	var a SocialAccount
	var activeInt int
	err := d.Conn.QueryRow(
		`SELECT id, platform, brand_name, handle, external_id, access_token_enc, refresh_token_enc, expires_at, metadata_json, is_active, updated_at
		FROM social_accounts
		WHERE id = ?`,
		id,
	).Scan(
		&a.ID,
		&a.Platform,
		&a.BrandName,
		&a.Handle,
		&a.ExternalID,
		&a.AccessTokenEnc,
		&a.RefreshTokenEnc,
		&a.ExpiresAt,
		&a.MetadataJSON,
		&activeInt,
		&a.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	a.IsActive = activeInt == 1
	return &a, nil
}

func (d *DB) GetActiveAccountByPlatform(platform string) (*SocialAccount, error) {
	var a SocialAccount
	var activeInt int
	err := d.Conn.QueryRow(
		`SELECT id, platform, brand_name, handle, external_id, access_token_enc, refresh_token_enc, expires_at, metadata_json, is_active, updated_at
		FROM social_accounts
		WHERE platform = ? AND is_active = 1
		ORDER BY id ASC
		LIMIT 1`,
		platform,
	).Scan(
		&a.ID,
		&a.Platform,
		&a.BrandName,
		&a.Handle,
		&a.ExternalID,
		&a.AccessTokenEnc,
		&a.RefreshTokenEnc,
		&a.ExpiresAt,
		&a.MetadataJSON,
		&activeInt,
		&a.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	a.IsActive = activeInt == 1
	return &a, nil
}

func (d *DB) DeleteSocialAccount(id int64) error {
	_, err := d.Conn.Exec(`DELETE FROM social_accounts WHERE id = ?`, id)
	return err
}

func (d *DB) CountUsers() (int, error) {
	var count int
	err := d.Conn.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

func (d *DB) CreateUser(name string, email string, passwordHash string) (int64, error) {
	res, err := d.Conn.Exec(
		`INSERT INTO users (name, email, password_hash) VALUES (?, ?, ?)`,
		name,
		email,
		passwordHash,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) GetUserByEmail(email string) (*User, error) {
	var u User
	err := d.Conn.QueryRow(
		`SELECT id, name, email, password_hash, created_at FROM users WHERE email = ?`,
		email,
	).Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (d *DB) CreateSession(userID int64, tokenHash string, expiresAt time.Time) error {
	_, err := d.Conn.Exec(
		`INSERT INTO sessions (user_id, token_hash, expires_at) VALUES (?, ?, ?)`,
		userID,
		tokenHash,
		expiresAt,
	)
	return err
}

func (d *DB) GetUserBySession(tokenHash string) (*User, error) {
	var u User
	err := d.Conn.QueryRow(
		`SELECT u.id, u.name, u.email, u.password_hash, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > CURRENT_TIMESTAMP`,
		tokenHash,
	).Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (d *DB) DeleteSession(tokenHash string) error {
	_, err := d.Conn.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *DB) ListPostsWithDetails(limit int) ([]Post, error) {
	rows, err := d.Conn.Query(
		`SELECT id, user_id, media_type, briefing, preset_slug, scheduled_at, status, created_at, updated_at
		FROM posts
		ORDER BY created_at DESC
		LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var posts []Post
	for rows.Next() {
		var p Post
		err := rows.Scan(
			&p.ID,
			&p.UserID,
			&p.MediaType,
			&p.Briefing,
			&p.PresetSlug,
			&p.ScheduledAt,
			&p.Status,
			&p.CreatedAt,
			&p.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		posts = append(posts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range posts {
		assets, err := d.GetPostAssets(posts[i].ID)
		if err == nil {
			posts[i].Assets = assets
		}
		targets, err := d.GetPostTargets(posts[i].ID)
		if err == nil {
			posts[i].Targets = targets
		}
	}

	return posts, nil
}

func (d *DB) GetPostAssets(postID int64) ([]MediaAsset, error) {
	rows, err := d.Conn.Query(
		`SELECT id, post_id, storage_driver, storage_key, original_name, mime_type, size_bytes, sort_order, cleaned_up, cleanup_after
		FROM media_assets
		WHERE post_id = ?
		ORDER BY sort_order ASC, id ASC`,
		postID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var assets []MediaAsset
	for rows.Next() {
		var a MediaAsset
		var cleaned int
		err := rows.Scan(
			&a.ID,
			&a.PostID,
			&a.StorageDriver,
			&a.StorageKey,
			&a.OriginalName,
			&a.MimeType,
			&a.SizeBytes,
			&a.SortOrder,
			&cleaned,
			&a.CleanupAfter,
		)
		if err != nil {
			return nil, err
		}
		a.CleanedUp = cleaned == 1
		assets = append(assets, a)
	}
	return assets, rows.Err()
}

func (d *DB) GetPostTargets(postID int64) ([]PostTarget, error) {
	rows, err := d.Conn.Query(
		`SELECT id, post_id, account_id, platform, title, caption, collaborators_json, tiktok_mode, tiktok_privacy, status, external_post_id, external_url, collab_pending, error_message, attempts, published_at
		FROM post_targets
		WHERE post_id = ?
		ORDER BY id ASC`,
		postID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []PostTarget
	for rows.Next() {
		var t PostTarget
		var collabJSON string
		var collabPending int
		err := rows.Scan(
			&t.ID,
			&t.PostID,
			&t.AccountID,
			&t.Platform,
			&t.Title,
			&t.Caption,
			&collabJSON,
			&t.TikTokMode,
			&t.TikTokPrivacy,
			&t.Status,
			&t.ExternalPostID,
			&t.ExternalURL,
			&collabPending,
			&t.ErrorMessage,
			&t.Attempts,
			&t.PublishedAt,
		)
		if err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(collabJSON), &t.Collaborators)
		t.CollabPending = collabPending == 1
		targets = append(targets, t)
	}
	return targets, rows.Err()
}
