package worker

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"sync"
	"time"

	"cosmic-post-hub/internal/crypto"
	"cosmic-post-hub/internal/db"
	"cosmic-post-hub/internal/platforms"
	"cosmic-post-hub/internal/storage"
)

type Scheduler struct {
	DB               *db.DB
	Store            storage.MediaStore
	Cipher           *crypto.Cipher
	Publishers       map[string]platforms.Publisher
	RetentionHours   int
	PollInterval     time.Duration
	triggerCh        chan struct{}
}

func NewScheduler(
	database *db.DB,
	store storage.MediaStore,
	cipher *crypto.Cipher,
	publishers map[string]platforms.Publisher,
	retentionHours int,
) *Scheduler {
	if retentionHours < 1 {
		retentionHours = 24
	}
	return &Scheduler{
		DB:             database,
		Store:          store,
		Cipher:         cipher,
		Publishers:     publishers,
		RetentionHours: retentionHours,
		PollInterval:   15 * time.Second,
		triggerCh:      make(chan struct{}, 1),
	}
}

// Trigger acorda o worker imediatamente quando um novo post é enviado para publicação.
func (s *Scheduler) Trigger() {
	select {
	case s.triggerCh <- struct{}{}:
	default:
	}
}

func (s *Scheduler) Start(ctx context.Context) {
	ticker := time.NewTicker(s.PollInterval)
	defer ticker.Stop()

	cleanupTicker := time.NewTicker(15 * time.Minute)
	defer cleanupTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.triggerCh:
			s.ProcessDuePosts(ctx)
		case <-ticker.C:
			s.ProcessDuePosts(ctx)
		case <-cleanupTicker.C:
			s.CleanupExpiredMedia(ctx)
		}
	}
}

func (s *Scheduler) ProcessDuePosts(ctx context.Context) {
	rows, err := s.DB.Conn.Query(
		`SELECT id
		FROM posts
		WHERE status = 'queued'
		  AND (scheduled_at IS NULL OR scheduled_at <= CURRENT_TIMESTAMP)
		ORDER BY created_at ASC
		LIMIT 5`,
	)
	if err != nil {
		log.Printf("[worker] erro ao buscar posts na fila: %v", err)
		return
	}

	var postIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			postIDs = append(postIDs, id)
		}
	}
	_ = rows.Close()

	for _, id := range postIDs {
		s.PublishPost(ctx, id)
	}
}

func (s *Scheduler) PublishPost(ctx context.Context, postID int64) {
	_, err := s.DB.Conn.Exec(
		`UPDATE posts SET status = 'publishing', updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		postID,
	)
	if err != nil {
		log.Printf("[worker] erro ao marcar post %d como publishing: %v", postID, err)
		return
	}

	var mediaType string
	if err := s.DB.Conn.QueryRow(`SELECT media_type FROM posts WHERE id = ?`, postID).Scan(&mediaType); err != nil {
		log.Printf("[worker] erro ao ler post %d: %v", postID, err)
		return
	}

	assets, err := s.DB.GetPostAssets(postID)
	if err != nil {
		log.Printf("[worker] erro ao buscar mídias do post %d: %v", postID, err)
		return
	}

	targets, err := s.DB.GetPostTargets(postID)
	if err != nil {
		log.Printf("[worker] erro ao buscar destinos do post %d: %v", postID, err)
		return
	}

	items := make([]platforms.MediaItem, 0, len(assets))
	for _, asset := range assets {
		a := asset
		pubURL, err := s.Store.PublicURL(a.StorageKey, 6*time.Hour)
		if err != nil {
			log.Printf("[worker] erro ao gerar URL pública para %s: %v", a.StorageKey, err)
			continue
		}
		items = append(items, platforms.MediaItem{
			PublicURL: pubURL,
			MimeType:  a.MimeType,
			SizeBytes: a.SizeBytes,
			Open: func(openCtx context.Context) (io.ReadCloser, int64, error) {
				return s.Store.Open(openCtx, a.StorageKey)
			},
		})
	}

	var wg sync.WaitGroup
	for _, target := range targets {
		if target.Status != "queued" && target.Status != "draft" {
			continue
		}
		t := target
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.publishSingleTarget(ctx, mediaType, items, t)
		}()
	}
	wg.Wait()

	s.recomputePostStatus(postID)
}

func (s *Scheduler) publishSingleTarget(
	ctx context.Context,
	mediaType string,
	items []platforms.MediaItem,
	target db.PostTarget,
) {
	_, _ = s.DB.Conn.Exec(
		`UPDATE post_targets
		SET status = 'publishing', attempts = attempts + 1, error_message = '', updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		target.ID,
	)

	pub, ok := s.Publishers[target.Platform]
	if !ok {
		s.markTargetFailed(target.ID, fmt.Sprintf("adaptador não encontrado para %s", target.Platform))
		return
	}

	var account *db.SocialAccount
	var err error
	if target.AccountID.Valid {
		account, err = s.DB.GetSocialAccountByID(target.AccountID.Int64)
	} else {
		account, err = s.DB.GetActiveAccountByPlatform(target.Platform)
	}
	if err != nil || account == nil {
		s.markTargetFailed(target.ID, fmt.Sprintf("nenhuma conta ativa conectada para %s", target.Platform))
		return
	}

	accessToken, err := s.Cipher.Decrypt(account.AccessTokenEnc)
	if err != nil {
		s.markTargetFailed(target.ID, "falha ao descriptografar access token da conta")
		return
	}
	refreshToken, _ := s.Cipher.Decrypt(account.RefreshTokenEnc)

	res, err := pub.Publish(ctx, platforms.PublishRequest{
		AccountExternalID: account.ExternalID,
		AccessToken:       accessToken,
		RefreshToken:      refreshToken,
		MediaType:         mediaType,
		Items:             items,
		Title:             target.Title,
		Caption:           target.Caption,
		Collaborators:     target.Collaborators,
		TikTokMode:        target.TikTokMode,
		TikTokPrivacy:     target.TikTokPrivacy,
	})
	if err != nil {
		s.markTargetFailed(target.ID, err.Error())
		return
	}

	// Se o provedor renovou o access token (ex.: YouTube), persiste criptografado
	if res.NewAccessToken != "" {
		if enc, encErr := s.Cipher.Encrypt(res.NewAccessToken); encErr == nil {
			_, _ = s.DB.Conn.Exec(
				`UPDATE social_accounts SET access_token_enc = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
				enc,
				account.ID,
			)
		}
	}

	collabPendingInt := 0
	if res.CollabPending {
		collabPendingInt = 1
	}

	_, _ = s.DB.Conn.Exec(
		`UPDATE post_targets
		SET status = 'published',
		    external_post_id = ?,
		    external_url = ?,
		    collab_pending = ?,
		    error_message = ?,
		    published_at = CURRENT_TIMESTAMP,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		res.ExternalPostID,
		res.ExternalURL,
		collabPendingInt,
		res.Note,
		target.ID,
	)
}

func (s *Scheduler) markTargetFailed(targetID int64, msg string) {
	_, _ = s.DB.Conn.Exec(
		`UPDATE post_targets
		SET status = 'failed', error_message = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?`,
		msg,
		targetID,
	)
}

func (s *Scheduler) recomputePostStatus(postID int64) {
	targets, err := s.DB.GetPostTargets(postID)
	if err != nil || len(targets) == 0 {
		return
	}

	publishedCount := 0
	failedCount := 0
	for _, t := range targets {
		switch t.Status {
		case "published":
			publishedCount++
		case "failed":
			failedCount++
		}
	}

	newStatus := "published"
	if publishedCount == 0 && failedCount > 0 {
		newStatus = "failed"
	} else if publishedCount > 0 && failedCount > 0 {
		newStatus = "partial"
	}

	_, _ = s.DB.Conn.Exec(
		`UPDATE posts SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		newStatus,
		postID,
	)

	// Agenda limpeza automática dos arquivos de mídia quando tudo for publicado com sucesso
	if newStatus == "published" {
		cleanupAt := time.Now().Add(time.Duration(s.RetentionHours) * time.Hour)
		_, _ = s.DB.Conn.Exec(
			`UPDATE media_assets SET cleanup_after = ? WHERE post_id = ? AND cleaned_up = 0`,
			sql.NullTime{Time: cleanupAt, Valid: true},
			postID,
		)
	}
}

func (s *Scheduler) CleanupExpiredMedia(ctx context.Context) {
	rows, err := s.DB.Conn.Query(
		`SELECT id, storage_key
		FROM media_assets
		WHERE cleaned_up = 0
		  AND cleanup_after IS NOT NULL
		  AND cleanup_after <= CURRENT_TIMESTAMP
		LIMIT 50`,
	)
	if err != nil {
		return
	}

	type item struct {
		id  int64
		key string
	}
	var toDelete []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.key); err == nil {
			toDelete = append(toDelete, it)
		}
	}
	_ = rows.Close()

	for _, it := range toDelete {
		if err := s.Store.Delete(ctx, it.key); err != nil {
			log.Printf("[cleanup] erro ao remover mídia %s: %v", it.key, err)
			continue
		}
		_, _ = s.DB.Conn.Exec(`UPDATE media_assets SET cleaned_up = 1 WHERE id = ?`, it.id)
	}
}
