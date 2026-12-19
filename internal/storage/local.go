package storage

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cosmic-post-hub/internal/crypto"
)

type LocalStore struct {
	baseDir       string
	baseURL       string
	signingSecret []byte
}

func NewLocalStore(baseDir string, baseURL string, signingSecret []byte) (*LocalStore, error) {
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("erro ao criar diretório de mídia local: %w", err)
	}
	return &LocalStore{
		baseDir:       baseDir,
		baseURL:       strings.TrimRight(baseURL, "/"),
		signingSecret: signingSecret,
	}, nil
}

func (s *LocalStore) DriverName() string {
	return "local"
}

func (s *LocalStore) resolvePath(key string) (string, error) {
	cleaned := filepath.Clean(strings.TrimPrefix(key, "/"))
	if strings.Contains(cleaned, "..") {
		return "", fmt.Errorf("chave de mídia inválida: %s", key)
	}
	full := filepath.Join(s.baseDir, cleaned)
	return full, nil
}

func (s *LocalStore) Save(_ context.Context, key string, r io.Reader, _ int64, _ string) (int64, error) {
	fullPath, err := s.resolvePath(key)
	if err != nil {
		return 0, err
	}

	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return 0, err
	}

	file, err := os.Create(fullPath)
	if err != nil {
		return 0, err
	}
	defer file.Close()

	written, err := io.Copy(file, r)
	if err != nil {
		_ = os.Remove(fullPath)
		return 0, err
	}

	return written, nil
}

func (s *LocalStore) Open(_ context.Context, key string) (io.ReadCloser, int64, error) {
	fullPath, err := s.resolvePath(key)
	if err != nil {
		return nil, 0, err
	}

	file, err := os.Open(fullPath)
	if err != nil {
		return nil, 0, err
	}

	stat, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, 0, err
	}

	return file, stat.Size(), nil
}

func (s *LocalStore) Delete(_ context.Context, key string) error {
	fullPath, err := s.resolvePath(key)
	if err != nil {
		return err
	}
	err = os.Remove(fullPath)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *LocalStore) PublicURL(key string, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		ttl = 6 * time.Hour
	}
	token := crypto.SignMediaToken(s.signingSecret, key, time.Now().Add(ttl))
	return fmt.Sprintf(
		"%s/media/%s?token=%s",
		s.baseURL,
		url.PathEscape(key),
		url.QueryEscape(token),
	), nil
}

func (s *LocalStore) VerifyToken(key string, token string) bool {
	return crypto.VerifyMediaToken(s.signingSecret, key, token, time.Now())
}
