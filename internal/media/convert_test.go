package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestEnsureJPEGIfPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, G: 100, B: 50, A: 255})

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("erro ao gerar PNG de teste: %v", err)
	}

	out, mime, name, err := EnsureJPEGIfPNG(&pngBuf, "image/png", "slide1.png")
	if err != nil {
		t.Fatalf("erro na conversão PNG->JPEG: %v", err)
	}
	if mime != "image/jpeg" {
		t.Fatalf("esperado image/jpeg, obtido %s", mime)
	}
	if name != "slide1.jpg" {
		t.Fatalf("esperado slide1.jpg, obtido %s", name)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("saída não é um JPEG válido: %v", err)
	}
}
