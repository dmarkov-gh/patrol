package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"patrol/internal/cmux"
)

const (
	themeTTL     = time.Minute
	themeTimeout = 2 * time.Second

	// Percent of the foreground (or background) mixed into each surface.
	mixPanel  = 94
	mixRaised = 90
	mixHover  = 88
	mixLine   = 82
	mixMute   = 70
	mixFaint  = 45

	percentMax  = 100
	minContrast = 4.5 // WCAG AA for body text

	// ANSI palette indexes the status colours take.
	ansiGreen   = 2
	ansiYellow  = 3
	ansiBlue    = 4
	ansiMagenta = 5
	ansiCyan    = 6
	ansiAccent  = 12

	// WCAG relative luminance and contrast constants.
	contrastFlare = .05
	srgbByteMax   = 255
	srgbKnee      = .04045
	srgbLowDiv    = 12.92
	srgbOffset    = .055
	srgbScale     = 1.055
	srgbGamma     = 2.4

	redShift = 16
	byteMask = 0xff
)

// themeCSS serves the cmux terminal themes as palettes over index.css; an unreadable theme leaves it empty.
func (s *Server) themeCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(s.themeBody(r.Context())))
}

func (s *Server) themeBody(ctx context.Context) string {
	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	if !s.themeAt.IsZero() && time.Since(s.themeAt) < themeTTL {
		return s.themeText
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), themeTimeout)
	defer cancel()

	light, dark, err := s.themes(ctx)

	s.themeText, s.themeAt = "", time.Now()
	if err == nil {
		s.themeText = themeRules(":root:root:not(.dark)", &light) + themeRules(":root.dark", &dark)
	}

	return s.themeText
}

func themeRules(selector string, t *cmux.Theme) string {
	var b strings.Builder

	mix := func(name string, a, c string, pct int) {
		fmt.Fprintf(&b, "--%s:color-mix(in srgb,%s %d%%,%s);", name, a, pct, c)
	}
	slot := func(name string, i int) {
		if t.Palette[i] != "" {
			fill := readableFill(t.Palette[i], t.Background, t.Foreground)
			fmt.Fprintf(&b, "--%s:%s;", name, fill)

			if on := onColor(fill, t.Background, t.Foreground); on != "" {
				fmt.Fprintf(&b, "--on-%s:%s;", name, on)
			}
		}
	}

	b.WriteString(selector + "{")
	fmt.Fprintf(&b, "--bg:%s;--fg:%s;", t.Background, t.Foreground)
	mix("panel", t.Background, t.Foreground, mixPanel)
	mix("raised", t.Background, t.Foreground, mixRaised)
	mix("hover", t.Background, t.Foreground, mixHover)
	mix("line", t.Background, t.Foreground, mixLine)
	mix("mute", t.Foreground, t.Background, muteMix(t.Background, t.Foreground))
	mix("faint", t.Foreground, t.Background, mixFaint)
	b.WriteString("--idle:var(--faint);")
	slot("fail", 1)
	slot("done", ansiGreen)
	slot("you", ansiYellow)
	slot("work", ansiBlue)
	slot("claude", ansiMagenta)
	slot("team", ansiCyan)

	if t.Palette[ansiAccent] != "" {
		slot("accent", ansiAccent)
	} else {
		slot("accent", ansiBlue)
	}

	b.WriteString("}\n")

	return b.String()
}

// muteMix is the smallest foreground percent from mixMute up that holds 4.5:1 on the panel surface; a bad hex gets mixMute.
func muteMix(bg, fg string) int {
	b, f := parseHex(bg), parseHex(fg)
	if b == nil || f == nil {
		return mixMute
	}

	toBg := [3]float64{float64(b[0]), float64(b[1]), float64(b[2])}
	toFg := [3]float64{float64(f[0]), float64(f[1]), float64(f[2])}
	ls := luminance(rgbHex(mixToward(b, toFg, percentMax-mixPanel)))

	for p := mixMute; p < percentMax; p++ {
		if contrast(luminance(rgbHex(mixToward(f, toBg, percentMax-p))), ls) >= minContrast {
			return p
		}
	}

	return percentMax
}

// onColor returns whichever of a, c reads better on fill, or "" when a hex colour does not parse.
func onColor(fill, a, c string) string {
	lf, la, lc := luminance(fill), luminance(a), luminance(c)
	if lf < 0 || la < 0 || lc < 0 {
		return ""
	}

	if contrast(la, lf) >= contrast(lc, lf) {
		return a
	}

	return c
}

func contrast(a, b float64) float64 {
	return (math.Max(a, b) + contrastFlare) / (math.Min(a, b) + contrastFlare)
}

// readableFill darkens (or lightens on a dark theme) fill until it holds 4.5:1 on the hover surface; a bad hex is returned as is.
func readableFill(fill, bg, fg string) string {
	f, b, c := parseHex(fill), parseHex(bg), parseHex(fg)
	if f == nil || b == nil || c == nil {
		return fill
	}

	ls := luminance(rgbHex(hoverSurface(b, c)))

	pole := [3]float64{255, 255, 255}
	if luminance(bg) > luminance(fg) {
		pole = [3]float64{}
	}

	for p := range 101 {
		m := mixToward(f, pole, p)

		if p == 100 || contrast(luminance(rgbHex(m)), ls) >= 4.5 {
			if p == 0 {
				return fill
			}

			return rgbHex(m)
		}
	}

	return fill
}

// hoverSurface is the hover background: bg with 12% of fg.
func hoverSurface(bg, fg []uint8) [3]float64 {
	var surface [3]float64

	for i := range surface {
		surface[i] = math.Round(float64(bg[i])*.88 + float64(fg[i])*.12)
	}

	return surface
}

// mixToward moves color p percent of the way to pole.
func mixToward(color []uint8, pole [3]float64, p int) [3]float64 {
	var m [3]float64

	for i := range m {
		m[i] = math.Round(float64(color[i])*(1-float64(p)/100) + pole[i]*float64(p)/100)
	}

	return m
}

func rgbHex(c [3]float64) string {
	return fmt.Sprintf("#%02x%02x%02x", int(c[0]), int(c[1]), int(c[2]))
}

// parseHex reads #rrggbb, or returns nil when it does not parse.
func parseHex(hex string) []uint8 {
	if len(hex) != 7 || hex[0] != '#' {
		return nil
	}

	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return nil
	}

	return []uint8{uint8(v >> redShift & byteMask), uint8(v >> 8 & byteMask), uint8(v & byteMask)}
}

// luminance is the WCAG relative luminance of #rrggbb, or -1 when it does not parse.
func luminance(hex string) float64 {
	v := parseHex(hex)
	if v == nil {
		return -1
	}

	lin := func(x uint8) float64 {
		f := float64(x) / srgbByteMax
		if f <= srgbKnee {
			return f / srgbLowDiv
		}

		return math.Pow((f+srgbOffset)/srgbScale, srgbGamma)
	}

	return .2126*lin(v[0]) + .7152*lin(v[1]) + .0722*lin(v[2])
}
