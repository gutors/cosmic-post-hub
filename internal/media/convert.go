package media

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"io"
	"strings"
)

// EnsureJPEGIfPNG converte imagens PNG para JPEG em memória (exigido pelo carrossel do TikTok).
func EnsureJPEGIfPNG(r io.Reader, mimeType string, filename string) ([]byte, string, string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, mimeType, filename, err
	}

	isPNG := strings.EqualFold(mimeType, "image/png") || strings.HasSuffix(strings.ToLower(filename), ".png")
	if !isPNG {
		return data, mimeType, filename, nil
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, mimeType, filename, fmt.Errorf("erro ao decodificar PNG: %w", err)
	}

	// Preenche transparência com fundo branco antes de codificar JPEG
	bounds := img.Bounds()
	opaque := image.NewRGBA(bounds)
	draw.Draw(opaque, bounds, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(opaque, bounds, img, bounds.Min, draw.Over)

	var out bytes.Buffer
	if err := jpeg.Encode(&out, opaque, &jpeg.Options{Quality: 90}); err != nil {
		return nil, mimeType, filename, fmt.Errorf("erro ao codificar JPEG: %w", err)
	}

	newName := strings.TrimSuffix(filename, ".png")
	newName = strings.TrimSuffix(newName, ".PNG") + ".jpg"
	return out.Bytes(), "image/jpeg", newName, nil
}
