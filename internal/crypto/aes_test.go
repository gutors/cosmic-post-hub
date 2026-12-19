package crypto

import (
	"testing"
	"time"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}

	c, err := NewCipher(key)
	if err != nil {
		t.Fatalf("erro ao criar cipher: %v", err)
	}

	secret := "EAABsbCS1iHgBO7exampleToken123456"
	enc, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("erro ao criptografar: %v", err)
	}
	if enc == secret {
		t.Fatal("texto criptografado não deveria ser igual ao original")
	}

	dec, err := c.Decrypt(enc)
	if err != nil {
		t.Fatalf("erro ao descriptografar: %v", err)
	}
	if dec != secret {
		t.Fatalf("esperado %q, obtido %q", secret, dec)
	}
}

func TestSignAndVerifyMediaToken(t *testing.T) {
	secret := []byte("super-secret-signing-key")
	key := "post_1/0_video.mp4"
	now := time.Now()

	token := SignMediaToken(secret, key, now.Add(10*time.Minute))
	if !VerifyMediaToken(secret, key, token, now) {
		t.Fatal("token válido foi rejeitado")
	}

	if VerifyMediaToken(secret, "outro/arquivo.mp4", token, now) {
		t.Fatal("token foi aceito para chave diferente")
	}

	if VerifyMediaToken(secret, key, token, now.Add(15*time.Minute)) {
		t.Fatal("token expirado foi aceito")
	}
}
