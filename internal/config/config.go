package config

import (
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	AppEnv              string
	Port                string
	BaseURL             string
	DatabasePath        string
	MediaDir            string
	MediaRetentionHours int

	TokenEncryptionKey []byte
	MediaSigningSecret []byte

	StorageDriver string

	R2AccountID       string
	R2AccessKeyID     string
	R2SecretAccessKey string
	R2Bucket          string
	R2PublicURL       string

	GeminiAPIKey string
	GeminiModel  string

	MetaAppID     string
	MetaAppSecret string

	GoogleClientID     string
	GoogleClientSecret string

	TikTokClientKey    string
	TikTokClientSecret string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	encKeyHex := getEnv(
		"TOKEN_ENCRYPTION_KEY",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	)
	encKey, err := hex.DecodeString(strings.TrimSpace(encKeyHex))
	if err != nil || len(encKey) != 32 {
		return nil, fmt.Errorf("TOKEN_ENCRYPTION_KEY deve conter exatamente 64 caracteres hex (32 bytes)")
	}

	retentionHours, err := strconv.Atoi(getEnv("MEDIA_RETENTION_HOURS", "24"))
	if err != nil || retentionHours < 1 {
		retentionHours = 24
	}

	cfg := &Config{
		AppEnv:              getEnv("APP_ENV", "development"),
		Port:                getEnv("PORT", "8080"),
		BaseURL:             strings.TrimRight(getEnv("BASE_URL", "http://localhost:8080"), "/"),
		DatabasePath:        getEnv("DATABASE_PATH", "./data/app.db"),
		MediaDir:            getEnv("MEDIA_DIR", "./data/media"),
		MediaRetentionHours: retentionHours,

		TokenEncryptionKey: encKey,
		MediaSigningSecret: []byte(getEnv("MEDIA_SIGNING_SECRET", "dev-media-signing-secret")),

		StorageDriver: strings.ToLower(getEnv("STORAGE_DRIVER", "local")),

		R2AccountID:       os.Getenv("R2_ACCOUNT_ID"),
		R2AccessKeyID:     os.Getenv("R2_ACCESS_KEY_ID"),
		R2SecretAccessKey: os.Getenv("R2_SECRET_ACCESS_KEY"),
		R2Bucket:          getEnv("R2_BUCKET", "cosmic-media"),
		R2PublicURL:       strings.TrimRight(os.Getenv("R2_PUBLIC_URL"), "/"),

		GeminiAPIKey: os.Getenv("GEMINI_API_KEY"),
		GeminiModel:  getEnv("GEMINI_MODEL", "gemini-2.5-flash"),

		MetaAppID:     os.Getenv("META_APP_ID"),
		MetaAppSecret: os.Getenv("META_APP_SECRET"),

		GoogleClientID:     os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),

		TikTokClientKey:    os.Getenv("TIKTOK_CLIENT_KEY"),
		TikTokClientSecret: os.Getenv("TIKTOK_CLIENT_SECRET"),
	}

	return cfg, nil
}

func (c *Config) IsProduction() bool {
	return strings.EqualFold(c.AppEnv, "production")
}

func getEnv(key string, fallback string) string {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	return val
}
