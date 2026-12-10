package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// The 1200x630 link-preview card (og:image), served as a JPEG. WhatsApp shows
// either the whole wide image or a centre square crop of it, so the card
// carries no text: the cover sits as a rounded square in the middle over a
// blurred, darkened copy of itself, and WhatsApp prints og:title and
// og:description next to it. Only the small "weif" wordmark sits in a corner,
// outside the centre square. Inter Bold is embedded under the SIL Open Font
// License (share_assets/OFL.txt).
const (
	shareCardWidth   = 1200
	shareCardHeight  = 630
	shareCardSquare  = 500
	shareCardRadius  = 44
	shareCardQuality = 80
	// shareCardDesign is part of the card's ?v= hash: bump it whenever the
	// drawing changes so link previews fetch the new image.
	shareCardDesign = "jpeg-v2"
)

//go:embed share_assets/Inter_700Bold.ttf
var interBoldTTF []byte

var (
	shareFontOnce sync.Once
	shareFontBold *opentype.Font
	shareFontErr  error

	shareCardGradientStart = color.NRGBA{0xEC, 0x48, 0x99, 0xFF} // pink
	shareCardGradientEnd   = color.NRGBA{0x6D, 0x28, 0xD9, 0xFF} // purple
)

func loadShareFont() error {
	shareFontOnce.Do(func() {
		shareFontBold, shareFontErr = opentype.Parse(interBoldTTF)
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

// shareCoverExists reports whether the plan's cover file is on disk.
func shareCoverExists(event *Event) bool {
	path, _ := shareCoverPath(event)
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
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

// shareCardJPEG returns the card for event, from the disk cache when present.
func shareCardJPEG(event *Event, code string) ([]byte, error) {
	version := shareCardVersion(event)
	dir := shareCardDir()
	path := filepath.Join(dir, code+"-"+version+".jpg")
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
	// Drop older versions of this plan's card (including the old PNG
	// cards), then write atomically.
	for _, pattern := range []string{code + "-*.jpg", code + "-*.png"} {
		if stale, err := filepath.Glob(filepath.Join(dir, pattern)); err == nil {
			for _, p := range stale {
				_ = os.Remove(p)
			}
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
	square := image.Rect(0, 0, shareCardSquare, shareCardSquare).Add(image.Pt(
		(shareCardWidth-shareCardSquare)/2,
		(shareCardHeight-shareCardSquare)/2,
	))

	cover := loadShareCover(event)
	if cover != nil {
		paintBlurredBackdrop(canvas, cover)
	} else {
		paintShareGradient(canvas, false)
		darken(canvas, 0.55)
	}
	drawSoftShadow(canvas, square, shareCardRadius)

	if cover != nil {
		drawCoverFill(canvas, square, cover, shareCardRadius)
	} else {
		tile := image.NewNRGBA(image.Rect(0, 0, shareCardSquare, shareCardSquare))
		paintShareGradient(tile, true)
		draw.DrawMask(canvas, square, tile, image.Point{}, roundedMask{w: shareCardSquare, h: shareCardSquare, r: shareCardRadius}, image.Point{}, draw.Over)
	}

	if err := loadShareFont(); err != nil {
		// Without the font the backdrop and cover still make a valid card.
		log.Printf("share card font: %v", err)
		return encodeJPEG(canvas)
	}
	white := image.NewUniform(color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF})
	if cover == nil {
		// The centre square is all a square crop shows, so it carries the
		// wordmark itself.
		big, err := newShareFace(shareFontBold, 120)
		if err == nil {
			defer big.Close()
			w := font.MeasureString(big, "weif").Round()
			drawText(canvas, big, white, square.Min.X+(square.Dx()-w)/2, square.Min.Y+square.Dy()/2+42, "weif")
		}
		return encodeJPEG(canvas)
	}
	mark, err := newShareFace(shareFontBold, 40)
	if err == nil {
		defer mark.Close()
		drawText(canvas, mark, white, 52, shareCardHeight-48, "weif")
	}
	return encodeJPEG(canvas)
}

func encodeJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: shareCardQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// paintBlurredBackdrop fills dst with a heavily blurred, darkened copy of
// src. Blurring a small copy and scaling it back up is far cheaper than a
// full-size Gaussian and looks the same at this strength.
func paintBlurredBackdrop(dst *image.NRGBA, src image.Image) {
	const smallW, smallH = 120, 63
	small := image.NewNRGBA(image.Rect(0, 0, smallW, smallH))
	draw.ApproxBiLinear.Scale(small, small.Bounds(), src, coverCrop(src.Bounds(), smallW, smallH), draw.Src, nil)
	for i := 0; i < 3; i++ {
		boxBlur(small, 3)
	}
	draw.BiLinear.Scale(dst, dst.Bounds(), small, small.Bounds(), draw.Src, nil)
	darken(dst, 0.62)
}

// boxBlur blurs img in place with a (2r+1)-wide box, horizontally then
// vertically, clamping at the edges.
func boxBlur(img *image.NRGBA, r int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	tmp := make([]uint8, len(img.Pix))
	pass := func(src, dst []uint8, horizontal bool) {
		lines, length := h, w
		if !horizontal {
			lines, length = w, h
		}
		for line := 0; line < lines; line++ {
			for i := 0; i < length; i++ {
				var sum [4]int
				for k := -r; k <= r; k++ {
					j := i + k
					if j < 0 {
						j = 0
					} else if j >= length {
						j = length - 1
					}
					var off int
					if horizontal {
						off = line*img.Stride + j*4
					} else {
						off = j*img.Stride + line*4
					}
					for c := 0; c < 4; c++ {
						sum[c] += int(src[off+c])
					}
				}
				var off int
				if horizontal {
					off = line*img.Stride + i*4
				} else {
					off = i*img.Stride + line*4
				}
				for c := 0; c < 4; c++ {
					dst[off+c] = uint8(sum[c] / (2*r + 1))
				}
			}
		}
	}
	pass(img.Pix, tmp, true)
	pass(tmp, img.Pix, false)
}

// darken scales every pixel's colour by factor (0..1).
func darken(img *image.NRGBA, factor float64) {
	for i := 0; i+3 < len(img.Pix); i += 4 {
		for c := 0; c < 3; c++ {
			img.Pix[i+c] = uint8(float64(img.Pix[i+c])*factor + 0.5)
		}
	}
}

// drawSoftShadow darkens a blurred rounded rectangle under rect so the cover
// lifts off the backdrop.
func drawSoftShadow(dst *image.NRGBA, rect image.Rectangle, radius int) {
	const scale = 4
	b := dst.Bounds()
	mask := image.NewNRGBA(image.Rect(0, 0, b.Dx()/scale, b.Dy()/scale))
	shadow := image.Rect(rect.Min.X/scale, (rect.Min.Y+14)/scale, rect.Max.X/scale, (rect.Max.Y+14)/scale)
	draw.DrawMask(mask, shadow, image.NewUniform(color.NRGBA{0, 0, 0, 0xFF}), image.Point{},
		roundedMask{w: shadow.Dx(), h: shadow.Dy(), r: radius / scale}, image.Point{}, draw.Over)
	for i := 0; i < 3; i++ {
		boxBlur(mask, 4)
	}
	// Scale alpha down so the shadow stays soft.
	for i := 3; i < len(mask.Pix); i += 4 {
		mask.Pix[i] = uint8(int(mask.Pix[i]) * 110 / 255)
	}
	full := image.NewNRGBA(b)
	draw.BiLinear.Scale(full, b, mask, mask.Bounds(), draw.Src, nil)
	draw.Draw(dst, b, full, b.Min, draw.Over)
}

// paintShareGradient fills img with the pink-to-purple brand gradient
// (reversed when flip is set, so the no-cover tile stands out).
func paintShareGradient(img *image.NRGBA, flip bool) {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	from, to := shareCardGradientStart, shareCardGradientEnd
	if flip {
		from, to = to, from
	}
	lerp := func(a, c uint8, t float64) uint8 { return uint8(float64(a) + (float64(c)-float64(a))*t + 0.5) }
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			t := float64(x-b.Min.X)/w*0.6 + float64(y-b.Min.Y)/h*0.4
			img.SetNRGBA(x, y, color.NRGBA{lerp(from.R, to.R, t), lerp(from.G, to.G, t), lerp(from.B, to.B, t), 0xFF})
		}
	}
}

// coverCrop returns the centre crop of src with the aspect ratio of w x h.
func coverCrop(sb image.Rectangle, w, h int) image.Rectangle {
	crop := sb
	if sb.Dx()*h > sb.Dy()*w {
		cw := sb.Dy() * w / h
		crop.Min.X = sb.Min.X + (sb.Dx()-cw)/2
		crop.Max.X = crop.Min.X + cw
	} else {
		ch := sb.Dx() * h / w
		crop.Min.Y = sb.Min.Y + (sb.Dy()-ch)/2
		crop.Max.Y = crop.Min.Y + ch
	}
	return crop
}

// drawCoverFill scales src to cover rect (centre crop) with rounded corners.
func drawCoverFill(dst *image.NRGBA, rect image.Rectangle, src image.Image, radius int) {
	rw, rh := rect.Dx(), rect.Dy()
	scaled := image.NewNRGBA(image.Rect(0, 0, rw, rh))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, coverCrop(src.Bounds(), rw, rh), draw.Src, nil)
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

func drawText(dst *image.NRGBA, face font.Face, src image.Image, x, y int, text string) {
	d := font.Drawer{Dst: dst, Src: src, Face: face, Dot: fixed.P(x, y)}
	d.DrawString(text)
}
