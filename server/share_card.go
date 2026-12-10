package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// The 1200x630 link-preview card (og:image). WhatsApp draws a large card only
// for wide images of about 1.91:1, so the cover sits on the left and the
// plan's title, date and place on the right. Inter is embedded under the SIL
// Open Font License (share_assets/OFL.txt).
const (
	shareCardWidth  = 1200
	shareCardHeight = 630
)

//go:embed share_assets/Inter_700Bold.ttf
var interBoldTTF []byte

//go:embed share_assets/Inter_500Medium.ttf
var interMediumTTF []byte

var (
	shareFontsOnce sync.Once
	shareFontBold  *opentype.Font
	shareFontMed   *opentype.Font
	shareFontErr   error

	shareCardGradientStart = color.NRGBA{0xEC, 0x48, 0x99, 0xFF} // pink
	shareCardGradientEnd   = color.NRGBA{0x6D, 0x28, 0xD9, 0xFF} // purple
)

func loadShareFonts() error {
	shareFontsOnce.Do(func() {
		if shareFontBold, shareFontErr = opentype.Parse(interBoldTTF); shareFontErr != nil {
			return
		}
		shareFontMed, shareFontErr = opentype.Parse(interMediumTTF)
	})
	return shareFontErr
}

// shareCardDir holds rendered cards next to the SQLite database: /data on Fly,
// server/.data locally. SHARE_CARDS_DIR overrides it (tests).
func shareCardDir() string {
	if dir := os.Getenv("SHARE_CARDS_DIR"); dir != "" {
		return dir
	}
	if _, err := os.Stat("/data"); err == nil {
		return "/data/share-cards"
	}
	return ".data/share-cards"
}

// shareCoverPath returns the file behind a plan's cover: its uploaded photo,
// or its catalog cover. The file may be missing (catalog covers are not in
// the repository), which callers must tolerate.
func shareCoverPath(event *Event) (path string, contentType string) {
	if event.CoverUploadID != nil && *event.CoverUploadID != "" && !strings.ContainsAny(*event.CoverUploadID, `/\.`) {
		return filepath.Join(eventCoverDir(), *event.CoverUploadID+".jpg"), "image/jpeg"
	}
	file := coverFileNameForKey(event.CoverKey)
	contentType = "image/png"
	if ext := strings.ToLower(filepath.Ext(file)); ext == ".jpg" || ext == ".jpeg" {
		contentType = "image/jpeg"
	}
	return filepath.Join(coverAssetsDir(), file), contentType
}

func loadShareCover(event *Event) image.Image {
	path, _ := shareCoverPath(event)
	f, err := os.Open(path)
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

// shareCardPNG returns the card for event, from the disk cache when present.
func shareCardPNG(event *Event, code string) ([]byte, error) {
	version := shareCardVersion(event)
	dir := shareCardDir()
	path := filepath.Join(dir, code+"-"+version+".png")
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		return data, nil
	}

	data, err := renderShareCard(event)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("share card cache: %v", err)
		return data, nil
	}
	// Drop older versions of this plan's card, then write atomically.
	if stale, err := filepath.Glob(filepath.Join(dir, code+"-*.png")); err == nil {
		for _, p := range stale {
			_ = os.Remove(p)
		}
	}
	tmp, err := os.CreateTemp(dir, code+"-*.tmp")
	if err != nil {
		log.Printf("share card cache: %v", err)
		return data, nil
	}
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
	return data, nil
}

func renderShareCard(event *Event) ([]byte, error) {
	canvas := image.NewNRGBA(image.Rect(0, 0, shareCardWidth, shareCardHeight))
	paintShareGradient(canvas)

	const margin = 60
	textLeft := margin + 20
	if cover := loadShareCover(event); cover != nil {
		size := shareCardHeight - 2*margin
		rect := image.Rect(margin, margin, margin+size, margin+size)
		drawCoverFill(canvas, rect, cover, 36)
		textLeft = rect.Max.X + 56
	}
	textRight := shareCardWidth - margin - 10

	if err := loadShareFonts(); err != nil {
		// Without fonts the gradient and cover still make a valid card.
		log.Printf("share card fonts: %v", err)
		return encodePNG(canvas)
	}

	white := image.NewUniform(color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF})
	soft := image.NewUniform(color.NRGBA{0xFF, 0xFF, 0xFF, 0xE0})
	maxWidth := textRight - textLeft

	titleFace, err := newShareFace(shareFontBold, 58)
	if err != nil {
		return encodePNG(canvas)
	}
	defer titleFace.Close()
	bodyFace, err := newShareFace(shareFontMed, 32)
	if err != nil {
		return encodePNG(canvas)
	}
	defer bodyFace.Close()
	markFace, err := newShareFace(shareFontBold, 44)
	if err != nil {
		return encodePNG(canvas)
	}
	defer markFace.Close()

	y := margin + 70
	title := sanitizeForFont(shareFontBold, event.Title)
	for _, line := range wrapText(titleFace, title, maxWidth, 3) {
		drawText(canvas, titleFace, white, textLeft, y, line)
		y += 70
	}
	y += 22

	schedule := parseShareSchedule(event)
	for _, line := range []string{schedule.pageDateTime(), shareLocationName(event.Location), shareAudienceCardLine(event)} {
		line = sanitizeForFont(shareFontMed, line)
		if line == "" {
			continue
		}
		wrapped := wrapText(bodyFace, line, maxWidth, 1)
		if len(wrapped) == 0 {
			continue
		}
		drawText(canvas, bodyFace, soft, textLeft, y, wrapped[0])
		y += 48
	}

	drawText(canvas, markFace, white, textLeft, shareCardHeight-margin-10, "weif")
	return encodePNG(canvas)
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func paintShareGradient(img *image.NRGBA) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	lerp := func(a, c uint8, t float64) uint8 { return uint8(float64(a) + (float64(c)-float64(a))*t + 0.5) }
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			t := (float64(x)/w*0.7 + float64(y)/h*0.3)
			img.SetNRGBA(x, y, color.NRGBA{
				lerp(shareCardGradientStart.R, shareCardGradientEnd.R, t),
				lerp(shareCardGradientStart.G, shareCardGradientEnd.G, t),
				lerp(shareCardGradientStart.B, shareCardGradientEnd.B, t),
				0xFF,
			})
		}
	}
}

// drawCoverFill scales src to cover rect (centre crop) with rounded corners.
func drawCoverFill(dst *image.NRGBA, rect image.Rectangle, src image.Image, radius int) {
	sb := src.Bounds()
	rw, rh := rect.Dx(), rect.Dy()
	crop := sb
	if sb.Dx()*rh > sb.Dy()*rw {
		w := sb.Dy() * rw / rh
		crop.Min.X = sb.Min.X + (sb.Dx()-w)/2
		crop.Max.X = crop.Min.X + w
	} else {
		h := sb.Dx() * rh / rw
		crop.Min.Y = sb.Min.Y + (sb.Dy()-h)/2
		crop.Max.Y = crop.Min.Y + h
	}
	scaled := image.NewNRGBA(image.Rect(0, 0, rw, rh))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, crop, draw.Src, nil)
	draw.DrawMask(dst, rect, scaled, image.Point{}, roundedMask{w: rw, h: rh, r: radius}, image.Point{}, draw.Over)
}

type roundedMask struct{ w, h, r int }

func (m roundedMask) ColorModel() color.Model { return color.AlphaModel }
func (m roundedMask) Bounds() image.Rectangle { return image.Rect(0, 0, m.w, m.h) }
func (m roundedMask) At(x, y int) color.Color {
	cx, cy := -1, -1
	switch {
	case x < m.r:
		cx = m.r
	case x >= m.w-m.r:
		cx = m.w - m.r - 1
	}
	switch {
	case y < m.r:
		cy = m.r
	case y >= m.h-m.r:
		cy = m.h - m.r - 1
	}
	if cx < 0 || cy < 0 {
		return color.Alpha{0xFF}
	}
	dx, dy := float64(x-cx), float64(y-cy)
	d := dx*dx + dy*dy
	r := float64(m.r)
	switch {
	case d <= (r-1)*(r-1):
		return color.Alpha{0xFF}
	case d >= r*r:
		return color.Alpha{0}
	default:
		// One-pixel antialiased edge.
		return color.Alpha{uint8(255 * (r*r - d) / (r*r - (r-1)*(r-1)))}
	}
}

func newShareFace(f *opentype.Font, size float64) (font.Face, error) {
	return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
}

// sanitizeForFont drops characters Inter cannot draw (emoji, non-Latin
// scripts) so the card never shows empty boxes, and collapses whitespace.
func sanitizeForFont(f *opentype.Font, text string) string {
	var buf sfnt.Buffer
	var b strings.Builder
	for _, r := range text {
		if r == '\n' || r == '\t' {
			r = ' '
		}
		if r != ' ' {
			if idx, err := f.GlyphIndex(&buf, r); err != nil || idx == 0 {
				continue
			}
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func drawText(dst *image.NRGBA, face font.Face, src image.Image, x, y int, text string) {
	d := font.Drawer{Dst: dst, Src: src, Face: face, Dot: fixed.P(x, y)}
	d.DrawString(text)
}

// wrapText greedily wraps text to maxWidth, returning at most maxLines lines;
// the last line is ellipsized when text is cut.
func wrapText(face font.Face, text string, maxWidth, maxLines int) []string {
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	limit := fixed.I(maxWidth)
	fits := func(s string) bool { return font.MeasureString(face, s) <= limit }

	lines := []string{}
	current := ""
	truncated := false
	for i := 0; i < len(words); i++ {
		word := words[i]
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if fits(candidate) {
			current = candidate
			continue
		}
		if current == "" {
			// A single word wider than the line: break it by characters.
			runes := []rune(word)
			n := len(runes)
			for n > 1 && !fits(string(runes[:n])) {
				n--
			}
			current = string(runes[:n])
			if n < len(runes) {
				words[i] = string(runes[n:])
				i--
			}
		} else {
			i--
		}
		lines = append(lines, current)
		current = ""
		if len(lines) == maxLines {
			truncated = i < len(words)-1
			break
		}
	}
	if current != "" && len(lines) < maxLines {
		lines = append(lines, current)
	}
	if truncated && len(lines) > 0 {
		last := lines[len(lines)-1]
		for last != "" && !fits(last+"…") {
			r := []rune(last)
			last = strings.TrimRight(string(r[:len(r)-1]), " ")
		}
		lines[len(lines)-1] = last + "…"
	}
	return lines
}
