package gui

import (
	"strings"
	"testing"

	"github.com/jesseduffield/lazygit/pkg/gocui"
	"github.com/jesseduffield/lazygit/pkg/gui/controllers/helpers"
	"github.com/jesseduffield/lazygit/pkg/gui/types"
	osc508 "github.com/osc508/go"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
)

// newTestSemanticTreeBuilder returns a builder for a screen of 40 by 20 without
// a repository.
func newTestSemanticTreeBuilder(t *testing.T) *semanticTreeBuilder {
	t.Helper()

	gui := NewDummyGui()
	g, err := gocui.NewGui(gocui.NewGuiOpts{Headless: true, SupportOverlaps: OverlappingEdges, Width: 40, Height: 20})
	assert.NoError(t, err)
	t.Cleanup(g.Close)
	gui.g = g
	assert.NoError(t, gui.createAllViews())

	contexts := gui.contextTree()
	gui.State = &GuiRepoState{Contexts: contexts}

	return &semanticTreeBuilder{
		gui:      gui,
		handlers: map[string]semanticHandler{},
		keys:     map[string]bool{},
		current:  contexts.Files,
	}
}

// show puts a view with some content at the top left of the screen, with room
// for the given number of lines.
func (self *semanticTreeBuilder) show(view *gocui.View, lines int, content string) {
	_, _ = self.gui.g.SetView(view.Name(), 0, 0, 20, lines+1, 0)
	view.Visible = true
	view.SetContent(content)
}

func semanticLabels(elements []*osc508.Element) []string {
	return lo.Map(elements, func(element *osc508.Element, _ int) string { return element.Label })
}

func TestSemanticsKeysAreUnique(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)

	assert.Equal(t, "commit", builder.key("commit"))
	assert.Equal(t, "commit#2", builder.key("commit"))
	assert.Equal(t, "commit#3", builder.key("commit"))
}

func TestSemanticsContentView(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	view := builder.gui.Views.Main
	view.Title = "Diff"
	builder.show(view, 3, "\x1b[32m+one\x1b[m\n\n three\nfour")

	document := builder.contentView(view, osc508.RoleDocument)

	assert.Equal(t, osc508.RoleDocument, document.Role)
	assert.Equal(t, "Diff", document.Label)
	assert.Equal(t, "lines 1 to 3 of 4", document.Description)
	assert.Equal(t, &osc508.Bounds{Col: 1, Row: 1, Cols: 19, Rows: 3}, document.Bounds)
	assert.Equal(t, []string{"+one", " three"}, semanticLabels(document.Children))
	assert.Equal(t, &osc508.Bounds{Col: 1, Row: 3, Cols: 19, Rows: 1}, document.Children[1].Bounds)
	assert.Empty(t, builder.focus)

	assert.NoError(t, builder.handlers[document.Key](osc508.Action{Key: document.Key, Name: osc508.ActionScrollDown}))
	assert.Equal(t, 1, view.OriginY())
}

func TestSemanticsContentViewWithSelection(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	builder.current = builder.gui.State.Contexts.Normal
	view := builder.gui.Views.Main
	view.Highlight = true
	builder.show(view, 3, "one\n\nthree\nfour")
	view.SetCursorY(2)

	list := builder.contentView(view, osc508.RoleDocument)

	assert.Equal(t, osc508.RoleListbox, list.Role)
	assert.Equal(t, []string{"one", builder.gui.c.Tr.Semantics.EmptyLine, "three"}, semanticLabels(list.Children))
	assert.Equal(t, osc508.False, list.Children[0].Selected)
	assert.Equal(t, osc508.True, list.Children[2].Selected)
	assert.Equal(t, list.Children[2].Key, builder.focus)
	assert.Equal(t, 3, list.Children[2].Pos)
	assert.Equal(t, 4, list.Children[2].Size)
}

func TestSemanticsContentViewWithSelectedChange(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	main := builder.gui.State.Contexts.Normal
	builder.current = main
	view := builder.gui.Views.Main
	view.Highlight = true
	content := func(content string, origin int, start int, end int) *osc508.Element {
		builder.handlers, builder.keys, builder.focus = map[string]semanticHandler{}, map[string]bool{}, ""
		builder.show(view, 4, content)
		view.SetOriginY(origin)
		view.SetCursorY(start - origin)
		view.SetRangeSelectStart(end)
		return builder.contentView(view, osc508.RoleDocument)
	}

	// The change is one item, with all its lines
	main.DiffSelectState().Mode = types.DiffSelectModeHunk
	list := content(" one\n-two\n+2\n three", 0, 1, 2)
	assert.Equal(t, []string{" one", "change of 2 lines, -two, +2", " three"}, semanticLabels(list.Children))
	change := list.Children[1]
	assert.Equal(t, change.Key, builder.focus)
	assert.Equal(t, osc508.True, change.Selected)
	assert.Equal(t, 2, change.Pos)
	assert.Equal(t, 4, change.Size)
	assert.Equal(t, &osc508.Bounds{Col: 1, Row: 2, Cols: 19, Rows: 2}, change.Bounds)
	assert.Contains(t, builder.handlers, change.Key)

	// Its first lines are still read when they're scrolled away
	list = content(" one\n-two\n+2\n three\n four\n five", 2, 1, 2)
	assert.Equal(t, change.Label, list.Children[0].Label)
	assert.Equal(t, change.Key, list.Children[0].Key)
	assert.Equal(t, &osc508.Bounds{Col: 1, Row: 1, Cols: 19, Rows: 1}, list.Children[0].Bounds)

	// A change of one line still differs from the line on its own
	content(" one\n+two\n three", 0, 1, 1)
	oneLineChange := builder.focus
	main.DiffSelectState().Mode = types.DiffSelectModeLine
	list = content(" one\n+two\n three", 0, 1, 1)
	assert.Equal(t, "+two", list.Children[1].Label)
	assert.NotEqual(t, oneLineChange, builder.focus)

	// Not all of a long change is read
	main.DiffSelectState().Mode = types.DiffSelectModeHunk
	list = content(strings.Repeat("+line\n", 13), 0, 0, 12)
	assert.Equal(t, "change of 13 lines"+strings.Repeat(", +line", 10)+", 3 more", list.Children[0].Label)
}

func TestSemanticsContentViewLineKeys(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	builder.current = builder.gui.State.Contexts.Normal
	view := builder.gui.Views.Main
	view.Highlight = true
	focused := func(content string, cursor int, origin int) string {
		builder.keys = map[string]bool{}
		builder.show(view, 3, content)
		view.SetOriginY(origin)
		view.SetCursorY(cursor - origin)
		builder.contentView(view, osc508.RoleDocument)
		return builder.focus
	}

	two := focused("+one\n+two\n+three", 1, 0)

	// The next line takes the place of one that's staged or discarded.
	assert.NotEqual(t, two, focused("+one\n+three", 1, 0))
	// The same line in another place is still the same.
	assert.Equal(t, two, focused("+two\n+three", 0, 0))

	// Lines with the same text are told apart, also when one is scrolled away.
	same := "{\n}\none\n}\ntwo"
	second := focused(same, 3, 1)
	assert.NotEqual(t, focused(same, 1, 1), second)
	assert.Equal(t, second, focused(same, 3, 2))
}

func TestSemanticsPopupMakesOtherViewsReadOnly(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	builder.popupFocused = true
	builder.show(builder.gui.Views.Main, 3, "one")

	document := builder.contentView(builder.gui.Views.Main, osc508.RoleDocument)

	assert.Empty(t, document.Actions)
	assert.Empty(t, builder.handlers)
}

func TestSemanticsList(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	ctx := builder.gui.State.Contexts.Suggestions
	builder.current = ctx
	builder.gui.State.SearchState = types.NewSearchState()
	ctx.State.Suggestions = []*types.Suggestion{{Label: "one"}, {Label: "two"}, {Label: "three"}}
	builder.show(ctx.GetView(), 2, "one\ntwo\nthree")
	ctx.GetList().SetSelection(1)

	list := builder.list(ctx, osc508.RoleListbox)

	assert.Equal(t, []string{"one", "two"}, semanticLabels(list.Children))
	two := list.Children[1]
	assert.Equal(t, osc508.RoleOption, two.Role)
	assert.Equal(t, 2, two.Pos)
	assert.Equal(t, 3, two.Size)
	assert.Equal(t, osc508.True, two.Selected)
	assert.Equal(t, two.Key, builder.focus)
	assert.Equal(t, []osc508.ActionName{osc508.ActionClick}, two.Actions)
}

func TestSemanticsPromptWithSuggestions(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	builder.current = builder.gui.State.Contexts.Prompt
	builder.gui.State.SearchState = types.NewSearchState()
	ctx := builder.gui.State.Contexts.Suggestions
	ctx.State.Suggestions = []*types.Suggestion{{Label: "one"}, {Label: "two"}}
	builder.show(builder.gui.Views.Prompt, 1, "")
	builder.show(ctx.GetView(), 2, "one\ntwo")

	dialog := builder.prompt()

	field, list := dialog.Children[0], dialog.Children[1]
	assert.Equal(t, osc508.RoleCombobox, field.Role)
	assert.Equal(t, osc508.True, field.Expanded)
	assert.Equal(t, []string{list.Key}, field.Controls)
	assert.Equal(t, field.Key, builder.focus)
}

func TestSemanticsTextField(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	view := builder.gui.Views.Prompt
	builder.current = builder.gui.State.Contexts.Prompt
	builder.show(view, 1, "")
	view.TextArea.TypeString("n\u00e9w")
	changes := 0

	field := builder.textField(view, "Name", func() { changes++ })

	assert.Equal(t, "n\u00e9w", field.Value)
	assert.Equal(t, &osc508.Selection{Anchor: 3, Focus: 3}, field.Selection)
	assert.Equal(t, field.Key, builder.focus)
	assert.Equal(t, []osc508.ActionName{osc508.ActionSetValue, osc508.ActionSetSelection}, field.Actions)

	handle := builder.handlers[field.Key]
	assert.NoError(t, handle(osc508.Action{Name: osc508.ActionSetSelection, Selection: osc508.Selection{Anchor: 1, Focus: 1}}))
	assert.Equal(t, 1, view.TextArea.GetCursorIndex())
	assert.Equal(t, 0, changes)

	// A field of one line can't be given two
	assert.NoError(t, handle(osc508.Action{Name: osc508.ActionSetValue, Value: "a\r\nb"}))
	assert.NotContains(t, view.TextArea.GetContent(), "\n")
	assert.Equal(t, 1, changes)

	// The prompt was closed since the tree was made
	view.Visible = false
	assert.NoError(t, handle(osc508.Action{Name: osc508.ActionSetValue, Value: "late"}))
	assert.NotEqual(t, "late", view.TextArea.GetContent())
}

func TestSemanticsPasswordCannotBeRead(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	view := builder.gui.Views.Prompt
	view.Mask = "*"

	field := builder.textField(view, "Password", func() {})

	assert.True(t, field.Secret)
	assert.Equal(t, []osc508.ActionName{osc508.ActionSetValue}, field.Actions)
}

func TestSemanticsTabsThatDontFit(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	gui := builder.gui
	gui.helpers = helpers.NewStubHelpers()
	view := gui.Views.Main
	builder.show(view, 1, "")
	view.Tabs = []string{"Local branches", "Remotes", "Tags"}

	tabs := builder.tabs(view, "branches")

	// The frame is 21 wide, and the title starts in its third column
	assert.Equal(t, []*osc508.Bounds{
		{Col: 2, Row: 0, Cols: 14, Rows: 1},
		{Col: 16, Row: 0, Cols: 5, Rows: 1},
		{Col: 16, Row: 0, Cols: 5, Rows: 1},
	}, lo.Map(tabs.Children, func(tab *osc508.Element, _ int) *osc508.Bounds { return tab.Bounds }))
}

func TestSemanticsPopupButtonsAreOnTheBottomEdge(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	view := builder.gui.Views.Confirmation
	builder.current = builder.gui.State.Contexts.Confirmation
	builder.show(view, 3, "Are you sure?")

	dialog := builder.confirmation()

	buttons := lo.Filter(dialog.Children, func(element *osc508.Element, _ int) bool { return element.Role == osc508.RoleButton })
	assert.Len(t, buttons, 2)
	for _, button := range buttons {
		assert.Equal(t, &osc508.Bounds{Col: 0, Row: 4, Cols: 21, Rows: 1}, button.Bounds)
	}
}

func TestSemanticsMenuFilter(t *testing.T) {
	builder := newTestSemanticTreeBuilder(t)
	gui := builder.gui
	gui.helpers = helpers.NewStubHelpers()
	menu := gui.State.Contexts.Menu
	builder.current = menu
	menu.SetMenuItems([]*types.MenuItem{{Label: "one"}, {Label: "two"}}, nil)
	menu.SetFilterAsYouType(true)
	builder.show(gui.Views.Menu, 2, "one\ntwo")
	gui.Views.MenuFilter.Visible = true

	focus := func() (string, string) {
		builder.handlers, builder.keys, builder.focus = map[string]semanticHandler{}, map[string]bool{}, ""
		filter, found := lo.Find(builder.menu().Children, func(element *osc508.Element) bool {
			return element.Role == osc508.RoleCombobox
		})
		if !found {
			return builder.focus, ""
		}
		if builder.focus == filter.Key {
			return "filter", filter.ActiveDescendant
		}
		return builder.focus, filter.ActiveDescendant
	}

	// Until the user types, keys drive the menu
	item, active := focus()
	assert.NotEqual(t, "filter", item)
	assert.Empty(t, active)

	menu.SetFilterStarted(true)
	focused, active := focus()
	assert.Equal(t, "filter", focused)
	assert.Equal(t, item, active)

	// The focus follows the user to an item, and back to the filter
	menu.SetAtItem(true)
	focused, active = focus()
	assert.Equal(t, item, focused)
	assert.Empty(t, active)

	assert.True(t, gui.menuFilterEditor(gui.Views.MenuFilter, gocui.NewKeyName(gocui.KeyArrowLeft)))
	focused, _ = focus()
	assert.Equal(t, "filter", focused)
}
