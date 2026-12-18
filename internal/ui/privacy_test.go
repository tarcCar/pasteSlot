package ui

import (
	"testing"

	"github.com/golang-gui/goui/gui"
	goui "github.com/golang-gui/goui/ui"

	"pasteslot/internal/app"
	"pasteslot/internal/config"
)

// Walk the declarative view without opening a native window.
type noticeTestContext struct {
	goui.BuildContext
	state  any
	labels []string
}

func (c *noticeTestContext) State() any     { return c.state }
func (c *noticeTestContext) SetState(s any) { c.state = s }

func (c *noticeTestContext) visit(view goui.View) {
	switch v := view.(type) {
	case goui.ComposeView:
		c.visit(v.Build(c))
	case *goui.BoxView, *goui.ScrollViewView, *goui.LabelView:
		widgetView := v.(goui.WidgetView)
		previous := c.state
		widget := widgetView.Mount(c)
		if label, ok := widget.(*gui.Label); ok {
			c.labels = append(c.labels, label.Text())
		} else {
			widgetView.Update(c, widget)
		}
		c.state = previous
	}
}

func (c *noticeTestContext) UpdateChild(_ goui.Bin, child goui.View, _ ...func(gui.Widget)) gui.Widget {
	c.visit(child)
	return nil
}

func (c *noticeTestContext) UpdateChildren(_ goui.Container, children []goui.View, _ ...func(int, gui.Widget)) []gui.Widget {
	for _, child := range children {
		c.visit(child)
	}
	return nil
}

func TestPrivacyWarningInSaveViewsOnly(t *testing.T) {
	session, err := NewSettingsSession(config.Defaults(), nil)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := Settings(session, NewSettingsFields(session.Draft()), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		mode app.Mode
		want bool
	}{
		{"settings", "", true},
		{"save popup", app.ModeSave, true},
		{"paste popup", app.ModePaste, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := settings
			if tc.mode != "" {
				var err error
				view, err = Popup(tc.mode, session.Draft().Slots, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx := &noticeTestContext{}
			ctx.visit(view)
			found := false
			for _, label := range ctx.labels {
				found = found || label == privacyWarning
			}
			if found != tc.want {
				t.Fatalf("warning present = %t, want %t", found, tc.want)
			}
		})
	}
}
