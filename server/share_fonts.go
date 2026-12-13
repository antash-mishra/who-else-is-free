package main

import (
	_ "embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Inter for the plan web page, the font the app uses. Latin subsets in WOFF2
// (about 21 KB each) of the @expo-google-fonts/inter files, under the SIL Open
// Font License (share_assets/OFL.txt). Rename a file when its contents change:
// browsers cache it for a year.

//go:embed share_assets/Inter_400Regular.woff2
var shareFontRegular []byte

//go:embed share_assets/Inter_500Medium.woff2
var shareFontMedium []byte

//go:embed share_assets/Inter_600SemiBold.woff2
var shareFontSemiBold []byte

var shareFonts = map[string][]byte{
	"inter-400.woff2": shareFontRegular,
	"inter-500.woff2": shareFontMedium,
	"inter-600.woff2": shareFontSemiBold,
}

func serveShareFont(c *gin.Context) {
	font, ok := shareFonts[c.Param("slug")]
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Data(http.StatusOK, "font/woff2", font)
}
