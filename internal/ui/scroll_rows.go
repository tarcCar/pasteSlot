package ui

import (
	"github.com/golang-gui/goui/gui"
	"github.com/golang-gui/goui/ui"
)

// scrollRows keeps the keyboard selection visible as the list changes.
type scrollRowsView struct {
	ui.ViewBase[scrollRowsView]
	child  ui.View
	active int
}

func scrollRows(child ui.View, active int) *scrollRowsView {
	v := &scrollRowsView{child: child, active: active}
	v.Self = v
	return v
}

func (v *scrollRowsView) Mount(ui.BuildContext) gui.Widget {
	scroll := gui.NewScrollView()
	scroll.SetDirection(gui.ScrollVertical)
	return scroll
}

func (v *scrollRowsView) Update(ctx ui.BuildContext, widget gui.Widget) {
	scroll := widget.(*gui.ScrollView)
	ctx.UpdateChild(scroll, v.child)
	ctx.AfterUpdate(func() {
		if child := scroll.Child(); child != nil {
			rows := child.Children()
			if v.active >= 0 && v.active < len(rows) {
				scroll.ScrollIntoView(rows[v.active].Rect())
			}
		}
	})
}

func (*scrollRowsView) Unmount(ui.BuildContext, gui.Widget) {}
