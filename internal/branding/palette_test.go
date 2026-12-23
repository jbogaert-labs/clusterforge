package branding

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Every accent colour, from black to white and from dull to garish, keeps
// accent text readable in both modes and gives button text the better of
// near black and white.
func TestPaletteContrast(t *testing.T) {
	var accents []string
	for _, v := range []int{0x00, 0x33, 0x66, 0x80, 0x99, 0xcc, 0xff} {
		for _, w := range []int{0x00, 0x80, 0xff} {
			accents = append(accents, fmt.Sprintf("#%02x%02x%02x", v, w, 0xff-v), fmt.Sprintf("#%02x%02x%02x", w, v, v))
		}
	}
	accents = append(accents, "#3b82f6", "#ffff00", "#00ff00", "#ffffff", "#000000", "#777777", "#e11d48", "#facc15")
	for _, a := range accents {
		p, err := NewPalette(a)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"500", "600", "700"} {
			for _, bg := range append(append([]rgb{}, lightSurfaces...), hexRGB(p.Light["50"]), hexRGB(p.Light["100"])) {
				if c := Contrast(hexRGB(p.Light[k]), bg); c < MinContrast {
					t.Errorf("%s light %s %s on %s: %.2f", a, k, p.Light[k], bg.hex(), c)
				}
			}
		}
		for _, k := range []string{"300", "400", "500", "600", "700"} {
			for _, bg := range append(append([]rgb{}, darkSurfaces...), hexRGB(p.Dark["50"]), hexRGB(p.Dark["950"])) {
				if c := Contrast(hexRGB(p.Dark[k]), bg); c < MinContrast {
					t.Errorf("%s dark %s %s on %s: %.2f", a, k, p.Dark[k], bg.hex(), c)
				}
			}
		}
		acc := hexRGB(p.Accent)
		// The WCAG limit picks near black above 0.179; the text keeps at
		// least 4:1 on the button, also right at the limit.
		if want := map[bool]string{true: nearBlack.hex(), false: "#ffffff"}[acc.luminance() > OnAccentLimit]; p.OnAccent != want {
			t.Errorf("%s: button text %s, want %s", a, p.OnAccent, want)
		}
		if c := Contrast(hexRGB(p.OnAccent), acc); c < 4 {
			t.Errorf("%s: button text %s has %.2f", a, p.OnAccent, c)
		}
		if p.Light["selection"] != mix(acc, lightPage, 0.22).hex() || p.Dark["selection"] != mix(acc, darkPage, 0.22).hex() {
			t.Errorf("%s: selection is not 22%% of the accent", a)
		}
	}
}

func TestOnAccentLimit(t *testing.T) {
	for a, want := range map[string]string{"#ffffff": "#0f0f0f", "#000000": "#ffffff", "#ffff00": "#0f0f0f", "#1d4ed8": "#ffffff"} {
		if p, _ := NewPalette(a); p.OnAccent != want {
			t.Errorf("%s: %s, want %s", a, p.OnAccent, want)
		}
	}
}

func TestNormalizeAccent(t *testing.T) {
	for in, want := range map[string]string{"#AABBCC": "#aabbcc", " 3b82f6 ": "#3b82f6"} {
		if got, err := NormalizeAccent(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "#abc", "red", "#12345g", "#1234567", "rgb(1,2,3)", "#aabbcc;}body{"} {
		var ve *ValidationError
		if _, err := NormalizeAccent(in); !errors.As(err, &ve) {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestSniff(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F'}
	webp := []byte("RIFF\x24\x00\x00\x00WEBPVP8 ")
	for in, want := range map[string]string{string(png): "image/png", string(jpeg): "image/jpeg", string(webp): "image/webp"} {
		if got, err := Sniff(Logo, []byte(in)); err != nil || got != want {
			t.Errorf("%q: %q %v", in[:4], got, err)
		}
	}
	refused := map[string][]byte{
		"svg":           []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"svg with xml":  []byte(`<?xml version="1.0"?><svg/>`),
		"gif":           []byte("GIF89a\x01\x00\x01\x00"),
		"html":          []byte("<html><body>"),
		"empty":         nil,
		"riff not webp": []byte("RIFF\x24\x00\x00\x00WAVEfmt "),
		"png name only": []byte("PNG"),
	}
	for name, in := range refused {
		var ve *ValidationError
		if _, err := Sniff(Background, in); !errors.As(err, &ve) {
			t.Errorf("%s accepted", name)
		}
	}
	big := append(append([]byte{}, png...), make([]byte, MaxSize[Logo])...)
	if _, err := Sniff(Logo, big); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Errorf("logo over 1 MB: %v", err)
	}
	if _, err := Sniff(Background, big); err != nil {
		t.Errorf("background of 1 MB: %v", err)
	}
	if _, err := Sniff(Background, append(big, make([]byte, MaxSize[Background])...)); err == nil {
		t.Error("background over 5 MB accepted")
	}
}
