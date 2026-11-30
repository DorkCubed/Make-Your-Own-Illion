// Package og draws the preview image shown when someone shares a link to a
// game (Open Graph / Twitter cards): the game's name, tagline and tier
// colours on its theme's background, 1200x630.
package og

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "image/jpeg" // logo images may be JPEG

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

// Size of the image, as recommended by the big platforms.
const (
	Width  = 1200
	Height = 630
	pad    = 80
)

var bold, regular *opentype.Font

func init() {
	var err error
	if bold, err = opentype.Parse(gobold.TTF); err != nil {
		panic(err)
	}
	if regular, err = opentype.Parse(goregular.TTF); err != nil {
		panic(err)
	}
}

func face(f *opentype.Font, size float64) font.Face {
	fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	return fc
}

// Render draws the preview image as PNG.
func Render(ill *content.Illion) ([]byte, error) {
	t := ill.Theme
	p := t.Dark
	bg := parse(p.Background, color.RGBA{17, 17, 20, 255})
	fg := parse(p.Text, color.RGBA{241, 241, 244, 255})
	muted := parse(p.Muted, color.RGBA{160, 160, 171, 255})
	accent := parse(p.Accent, color.RGBA{140, 158, 255, 255})

	img := image.NewRGBA(image.Rect(0, 0, Width, Height))
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	fill(img, image.Rect(0, 0, Width, 14), accent)

	// Logo (raster images only; emoji need a colour font we don't ship).
	x := pad
	if logo := loadLogo(ill); logo != nil {
		r := image.Rect(pad, 110, pad+130, 240)
		xdraw.CatmullRom.Scale(img, r, logo, logo.Bounds(), xdraw.Over, nil)
		x = pad + 160
	}

	// Name, shrunk until it fits.
	name := ill.Config.Name
	size := 104.0
	nameFace := face(bold, size)
	for size > 48 && measure(nameFace, name) > Width-x-pad {
		size -= 6
		nameFace = face(bold, size)
	}
	text(img, nameFace, name, x, 215, fg)

	// Tagline, wrapped to three lines.
	tagFace := face(regular, 42)
	y := 300
	for i, line := range wrap(tagFace, ill.Config.Tagline, Width-2*pad) {
		if i == 3 {
			break
		}
		text(img, tagFace, line, pad, y, muted)
		y += 56
	}

	// Tier ladder along the bottom, rarest first.
	tiers := append([]content.Tier(nil), ill.Config.Tiers...)
	sort.SliceStable(tiers, func(i, j int) bool { return tiers[i].Points > tiers[j].Points })
	label := func(t content.Tier) string { return t.Label + "  " + strconv.Itoa(t.Points) }
	var labelFace font.Face
	for size := 28.0; ; size -= 2 { // shrink until the whole ladder fits
		labelFace = face(bold, size)
		total := 0
		for _, tier := range tiers {
			total += measure(labelFace, label(tier)) + 52 + 14
		}
		if total <= Width-2*pad || size <= 16 {
			break
		}
	}
	cx := pad
	for _, tier := range tiers {
		label := label(tier)
		w := measure(labelFace, label) + 52
		if cx+w > Width-pad {
			break
		}
		c := parse(t.TierStyle(tier.ID).Color, accent)
		fill(img, image.Rect(cx, 500, cx+w, 560), mix(c, bg, 0.22))
		fill(img, image.Rect(cx, 500, cx+8, 560), c)
		text(img, labelFace, label, cx+24, 540, fg)
		cx += w + 14
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func loadLogo(ill *content.Illion) image.Image {
	p := ill.Theme.Logo.Image
	if p == "" || strings.Contains(p, "..") || filepath.IsAbs(p) {
		return nil
	}
	f, err := os.Open(filepath.Join(ill.Dir, p))
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	return img
}

func text(dst draw.Image, f font.Face, s string, x, y int, c color.Color) {
	d := &font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

func measure(f font.Face, s string) int { return font.MeasureString(f, s).Round() }

func wrap(f font.Face, s string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		try := strings.TrimSpace(line + " " + word)
		if line != "" && measure(f, try) > width {
			lines = append(lines, line)
			line = word
			continue
		}
		line = try
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func fill(img *image.RGBA, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Src)
}

// mix blends a over b; amount is a's weight.
func mix(a, b color.RGBA, amount float64) color.RGBA {
	m := func(x, y uint8) uint8 { return uint8(float64(x)*amount + float64(y)*(1-amount)) }
	return color.RGBA{m(a.R, b.R), m(a.G, b.G), m(a.B, b.B), 255}
}

// parse reads #rgb, #rrggbb or #rrggbbaa.
func parse(s string, fallback color.RGBA) color.RGBA {
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 && len(s) != 8 {
		return fallback
	}
	v, err := strconv.ParseUint(s[:6], 16, 32)
	if err != nil {
		return fallback
	}
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}
