package og

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

func TestRender(t *testing.T) {
	ill, err := content.Load("../../illions/brazillion")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Render(ill)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != Width || b.Dy() != Height {
		t.Fatalf("size = %v", b)
	}
}
