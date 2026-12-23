package branding

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// MinContrast is the contrast that links, borders and other accent text keep
// against the backgrounds they sit on, in light and in dark mode (WCAG AA for
// normal text).
const MinContrast = 4.5

// OnAccentLimit is the relative luminance above which text on the accent
// colour is near black instead of white. At 0.179 both give the same
// contrast, so this always picks the better of the two.
const OnAccentLimit = 0.179

// The backgrounds that accent text must stay readable on. Light: white cards
// and the slate-100 of hovered rows; dark: slate-900 and the slate-800 cards.
var (
	lightSurfaces = []rgb{hexRGB("#ffffff"), hexRGB("#f8fafc"), hexRGB("#f1f5f9")}
	darkSurfaces  = []rgb{hexRGB("#0f172a"), hexRGB("#1e293b"), hexRGB("#020617")}
	white         = hexRGB("#ffffff")
	black         = hexRGB("#000000")
	nearBlack     = hexRGB("#0f0f0f")
	lightPage     = hexRGB("#ffffff")
	darkPage      = hexRGB("#0f172a")
)

// Palette is what the interface needs to show an accent colour: the shades
// of the brand colour per mode, and the colours of a filled button.
type Palette struct {
	Accent      string            `json:"accent"`
	OnAccent    string            `json:"on_accent"`
	AccentHover string            `json:"accent_hover"`
	Light       map[string]string `json:"light"`
	Dark        map[string]string `json:"dark"`
}

var hexRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// NormalizeAccent accepts #rrggbb or rrggbb in any case and gives #rrggbb in
// lower case.
func NormalizeAccent(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if !strings.HasPrefix(s, "#") {
		s = "#" + s
	}
	if !hexRe.MatchString(s) {
		return "", &ValidationError{"accentkleur: geef een kleur als #rrggbb"}
	}
	return s, nil
}

// NewPalette works out the shades for an accent colour. Text in the accent
// colour (links, borders, focus rings) is darkened in light mode and
// lightened in dark mode until it has a contrast of at least MinContrast
// against every surface it can sit on, selections included.
func NewPalette(accent string) (Palette, error) {
	accent, err := NormalizeAccent(accent)
	if err != nil {
		return Palette{}, err
	}
	a := hexRGB(accent)
	on := white
	if a.luminance() > OnAccentLimit {
		on = nearBlack
	}
	light := map[string]string{
		"50":        mix(a, lightPage, 0.12).hex(),
		"100":       mix(a, lightPage, 0.20).hex(),
		"200":       mix(a, lightPage, 0.35).hex(),
		"300":       mix(a, lightPage, 0.55).hex(),
		"400":       mix(a, lightPage, 0.75).hex(),
		"950":       mix(a, black, 0.30).hex(),
		"selection": mix(a, lightPage, 0.22).hex(),
	}
	// Accent text also sits on the light shades of the accent itself.
	lightBG := append(append([]rgb{}, lightSurfaces...), hexRGB(light["50"]), hexRGB(light["100"]))
	text := readable(a, black, lightBG)
	for _, k := range []string{"500", "600", "700"} {
		light[k] = text.hex()
	}
	dark := map[string]string{
		"50":        mix(a, darkPage, 0.15).hex(),
		"100":       mix(a, darkPage, 0.20).hex(),
		"200":       mix(a, darkPage, 0.30).hex(),
		"950":       mix(a, darkPage, 0.22).hex(),
		"selection": mix(a, darkPage, 0.22).hex(),
	}
	darkBG := append(append([]rgb{}, darkSurfaces...), hexRGB(dark["50"]), hexRGB(dark["100"]), hexRGB(dark["950"]))
	text = readable(a, white, darkBG)
	for _, k := range []string{"300", "400", "500", "600", "700"} {
		dark[k] = text.hex()
	}
	return Palette{
		Accent:      accent,
		OnAccent:    on.hex(),
		AccentHover: mix(black, a, 0.12).hex(),
		Light:       light,
		Dark:        dark,
	}, nil
}

// readable mixes c towards to in small steps until it reaches MinContrast
// against every background. Pure black or white always does on these
// backgrounds, so this ends.
func readable(c, to rgb, bgs []rgb) rgb {
	for i := 0; i <= 50; i++ {
		x := mix(to, c, float64(i)/50)
		ok := true
		for _, bg := range bgs {
			if Contrast(x, bg) < MinContrast {
				ok = false
				break
			}
		}
		if ok {
			return x
		}
	}
	return to
}

// rgb is a colour in sRGB, each channel 0..255.
type rgb struct{ r, g, b float64 }

func hexRGB(s string) rgb {
	v, err := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	if err != nil {
		panic("branding: bad colour " + s)
	}
	return rgb{float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff)}
}

func (c rgb) hex() string {
	ch := func(f float64) int { return int(math.Round(math.Max(0, math.Min(255, f)))) }
	return fmt.Sprintf("#%02x%02x%02x", ch(c.r), ch(c.g), ch(c.b))
}

// mix gives t of a and 1-t of b, like CSS color-mix in srgb.
func mix(a, b rgb, t float64) rgb {
	return rgb{a.r*t + b.r*(1-t), a.g*t + b.g*(1-t), a.b*t + b.b*(1-t)}
}

// luminance is the relative luminance of WCAG 2.
func (c rgb) luminance() float64 {
	ch := func(v float64) float64 {
		v /= 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(c.r) + 0.7152*ch(c.g) + 0.0722*ch(c.b)
}

// Contrast is the WCAG contrast ratio of two colours, 1 to 21. The colours
// are rounded to whole channels first, as the browser shows them.
func Contrast(a, b rgb) float64 {
	a, b = hexRGB(a.hex()), hexRGB(b.hex())
	la, lb := a.luminance(), b.luminance()
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}
