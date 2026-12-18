package ui

import (
	"embed"
	"image"
	"image/color"
	_ "image/png"
	"strings"

	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/layout"
	"github.com/golang-gui/goui/style"
	"github.com/golang-gui/goui/ui"

	"pasteslot/internal/config"
)

//go:embed pasteslot.png
var artwork embed.FS

var appIcon = func() image.Image {
	f, err := artwork.Open("pasteslot.png")
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, _ := image.Decode(f)
	return img
}()

func rgb(hex uint32) color.RGBA {
	return color.RGBA{R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex), A: 255}
}

// EffectiveTheme resolves the system preference without changing the saved value.
func EffectiveTheme(preference config.Theme, system ui.ColorScheme) config.Theme {
	if preference == config.ThemeSystem {
		if system == ui.ColorSchemeDark {
			return config.ThemeDark
		}
		return config.ThemeLight
	}
	if preference == config.ThemeLight {
		return config.ThemeLight
	}
	return config.ThemeDark
}

// StyleSheet extends GOUI's built-in rules so native widget parts remain available.
func StyleSheet(theme config.Theme) style.StyleSheet {
	bg, surface, inset, border := rgb(0x191919), rgb(0x303030), rgb(0x242424), rgb(0x454545)
	text, muted, accent, selected := rgb(0xf4f4f4), rgb(0xb8b8b8), rgb(0x63a9ff), rgb(0x343c48)
	if theme == config.ThemeLight {
		bg, surface, inset, border = rgb(0xf6f6f6), rgb(0xffffff), rgb(0xeceff3), rgb(0xc9cdd3)
		text, muted, accent, selected = rgb(0x202124), rgb(0x525860), rgb(0x1765bd), rgb(0xdceafb)
	}
	rules := gui.DefaultStyleRules()
	rules = append(rules,
		style.Name("window").BackgroundColor(bg),
		style.Name("label").ForegroundColor(text).FontSize(12),
		style.Name("heading").ForegroundColor(text).FontSize(16).FontWeight(style.FontWeightBold),
		style.Name("secondary").ForegroundColor(muted).FontSize(11),
		style.Name("accent").ForegroundColor(accent).FontSize(12),
		style.Name("panel").BackgroundColor(surface).BorderColor(border).BorderWidth(1).Radius(12),
		style.Name("inset").BackgroundColor(inset).Radius(8),
		style.Name("badge").BackgroundColor(inset).BorderColor(border).BorderWidth(1).Radius(6).ForegroundColor(text).FontSize(11),
	)
	for _, name := range []string{"button", "row", "selected-row", "primary"} {
		base := surface
		if name == "row" {
			base = inset
		}
		if name == "selected-row" || name == "primary" {
			base = selected
		}
		rules = append(rules,
			style.Name(name).BackgroundColor(base).ForegroundColor(text).BorderColor(border).BorderWidth(1).Radius(8).FontSize(12),
			style.Name(name).State(style.Hovered).BackgroundColor(selected).BorderColor(accent),
			style.Name(name).State(style.Pressed).BackgroundColor(inset).BorderColor(accent),
			style.Name(name).State(style.FocusVisible).BorderColor(accent).BorderWidth(2),
			style.Name(name).State(style.Disabled).ForegroundColor(muted).BackgroundColor(inset),
		)
	}
	rules = append(rules, style.Name("selected-row").State(style.Disabled).BackgroundColor(selected).BorderColor(accent))
	for _, name := range []string{"text-input", "text-view"} {
		rules = append(rules,
			style.Name(name).BackgroundColor(inset).ForegroundColor(text).BorderColor(border).BorderWidth(1).Radius(8).FontSize(12),
			style.Name(name).State(style.Focused).BorderColor(accent),
			style.Name(name).Part("frame").BorderColor(border).BorderWidth(1).Radius(8),
			style.Name(name).Part("frame").State(style.Focused).BorderColor(accent),
			style.Name(name).Part("caret").ForegroundColor(text),
			style.Name(name).Part("placeholder").ForegroundColor(muted),
			style.Name(name).Part("selection").BackgroundColor(selected),
			style.Name(name).Part("selection").State(style.Focused).BackgroundColor(selected),
		)
	}
	return style.Sheet(rules...)
}

func heading(text string) ui.View { return ui.Label(text).Style("heading") }
func secondary(text string) ui.View {
	return ui.Label(text).Style("secondary").WrapMode(gui.WrapWordChar)
}

func badge(text string) ui.View {
	return ui.VBox(ui.Label(text).Style("badge")).Padding(5).Style("badge")
}
func panel(children ...ui.View) *ui.BoxView {
	return ui.VBox(children...).Spacing(8).Padding(16).Style("panel").CrossAlign(layout.CrossStretch)
}
func action(text string, primary bool, fn func()) *ui.ButtonView {
	b := ui.Button(text).Padding(10).OnClick(fn)
	if primary {
		return b.Style("primary")
	}
	return b
}

// Preview returns a single-line, bounded display value without modifying the capture.
func Preview(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return text
}
