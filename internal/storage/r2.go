package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// R2Store implementa armazenamento S3-compatível no Cloudflare R2 usando AWS SigV4 em pure Go.
type R2Store struct {
	accountID       string
	accessKeyID     string
	secretAccessKey string
	bucket          string
	publicURL       string
	httpClient      *http.Client
}

func NewR2Store(
	accountID string,
	accessKeyID string,
	secretAccessKey string,
	bucket string,
	publicURL string,
) (*R2Store, error) {
	if accountID == "" || accessKeyID == "" || secretAccessKey == "" || bucket == "" {
		return nil, errors.New("configuração incompleta do Cloudflare R2 (verifique R2_ACCOUNT_ID, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY e R2_BUCKET)")
	}
	return &R2Store{
		accountID:       accountID,
		accessKeyID:     accessKeyID,
		secretAccessKey: secretAccessKey,
		bucket:          bucket,
		publicURL:       strings.TrimRight(publicURL, "/"),
		httpClient:      &http.Client{Timeout: 10 * time.Minute},
	}, nil
}

func (s *R2Store) DriverName() string {
	return "r2"
}

func (s *R2Store) endpointHost() string {
	return fmt.Sprintf("%s.r2.cloudflarestorage.com", s.accountID)
}

func (s *R2Store) objectURL(key string) string {
	cleaned := strings.TrimPrefix(key, "/")
	return fmt.Sprintf("https://%s/%s/%s", s.endpointHost(), s.bucket, cleaned)
}

func (s *R2Store) Save(ctx context.Context, key string, r io.Reader, size int64, contentType string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, s.objectURL(key), r)
	if err != nil {
		return 0, err
	}
	if size > 0 {
		req.ContentLength = size
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	s.signRequest(req, "UNSIGNED-PAYLOAD", time.Now().UTC())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return 0, fmt.Errorf("falha no upload R2 (%d): %s", resp.StatusCode, string(body))
	}

	return size, nil
}

func (s *R2Store) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.objectURL(key), nil)
	if err != nil {
		return nil, 0, err
	}

	s.signRequest(req, "UNSIGNED-PAYLOAD", time.Now().UTC())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, 0, fmt.Errorf("falha ao ler objeto R2 (%d): %s", resp.StatusCode, string(body))
	}

	return resp.Body, resp.ContentLength, nil
}

func (s *R2Store) Delete(ctx context.Context, key string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.objectURL(key), nil)
	if err != nil {
		return err
	}

	s.signRequest(req, "UNSIGNED-PAYLOAD", time.Now().UTC())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("falha ao remover objeto R2 (%d): %s", resp.StatusCode, string(body))
	}
	return nil
}

func (s *R2Store) PublicURL(key string, _ time.Duration) (string, error) {
	if s.publicURL == "" {
		return "", errors.New("R2_PUBLIC_URL não configurado (necessário para Meta/TikTok baixarem a mídia)")
	}
	cleaned := strings.TrimPrefix(key, "/")
	return fmt.Sprintf("%s/%s", s.publicURL, url.PathEscape(cleaned)), nil
}

func (s *R2Store) signRequest(req *http.Request, payloadHash string, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	region := "auto"
	service := "s3"

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders := fmt.Sprintf(
		"host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n",
		req.URL.Host,
		payloadHash,
		amzDate,
	)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"

	canonicalRequest := strings.Join([]string{
		req.Method,
		req.URL.EscapedPath(),
		req.URL.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		sha256Hex(canonicalRequest),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+s.secretAccessKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKeyID,
		credentialScope,
		signedHeaders,
		signature,
	)
	req.Header.Set("Authorization", authHeader)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}
