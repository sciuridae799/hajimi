//go:build media_live

package core

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"testing"
)

// Requires a local, offline hajimi-media-sandbox:v1 image. Public speech samples only.
// Nothing is sent to the QQ bot, an external model, or a third-party upload API.
func TestMediaPublicSmoke(t *testing.T) {
	for _, test := range []string{"frames", "audio", "douyin"} {
		t.Run(test, func(t *testing.T) {
			var b []byte
			var e error
			if test == "douyin" {
				sample := os.Getenv("MON3TR_PUBLIC_DOUYIN_CLIP")
				if sample == "" {
					t.Skip("set MON3TR_PUBLIC_DOUYIN_CLIP to a local public speech sample produced by dyscope")
				}
				b, e = os.ReadFile(sample)
			} else {
				b, e = biliMedia(t.Context(), "https://www.bilibili.com/video/BV1YmEN6nECz/", test)
			}
			if e != nil {
				t.Fatal(e)
			}
			mode := test
			if test == "douyin" {
				mode = "video"
			}
			preview, e := previewAV(t.Context(), b, mode)
			if e != nil {
				t.Fatal(e)
			}
			grid, _ := base64.StdEncoding.DecodeString(preview.Grid)
			audio, _ := base64.StdEncoding.DecodeString(preview.Audio)
			if mode != "audio" && (len(grid) < 24 || http.DetectContentType(grid) != "image/png" || binary.BigEndian.Uint32(grid[16:20]) != 1200 || binary.BigEndian.Uint32(grid[20:24]) != 640) {
				t.Fatal("expected 1200 x 640 PNG")
			}
			if mode != "frames" && len(audio) < 100 {
				t.Fatal("missing audio")
			}
			fmt.Printf("mode=%s input=%d duration=%.2f frames=%d audio=%d\n", mode, len(b), preview.Duration, len(grid), len(audio))
		})
	}
}
