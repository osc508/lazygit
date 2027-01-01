package gui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jesseduffield/lazygit/pkg/gocui"
	"github.com/jesseduffield/lazygit/pkg/gui/context"
	"github.com/jesseduffield/lazygit/pkg/gui/types"
	"github.com/jesseduffield/lazygit/pkg/utils"
	osc508 "github.com/osc508/go"
	"github.com/samber/lo"
)

// semantics describes lazygit's interface to the terminal as a tree of controls
// (OSC 508, the Semantic Tree Protocol), so that screen readers can tell panels,
// lists and selections from text and lines.
//
// The tree is built from the views and contexts after a frame is drawn, and only
// while something is reading it. Nobody reads it unless the terminal supports
// the protocol and has, say, a screen reader attached.
type semantics struct {
	gui    *Gui
	client *osc508.Client

	// What to do about the actions that the last tree offered, by the key of the
	// element. Only touched on the UI thread.
	handlers map[string]semanticHandler
	// The last error from building or sending a tree, so that we log it once
	// rather than for every frame.
	lastError string
}

type semanticHandler func(osc508.Action) error

func newSemantics(gui *Gui) *semantics {
	if !gui.g.TerminalAnswersQueries() {
		return nil
	}
	self := &semantics{gui: gui}

	self.client = osc508.New(gui.g.TerminalOutput(), osc508.Options{
		Name:        "lazygit",
		TextActions: true,
		// Drawing any frame publishes the tree
		OnDemand: func() { gui.onUIThreadBackground(func() error { return nil }) },
		OnAction: func(action osc508.Action) {
			gui.onUIThread(func() error { return self.handleAction(action) })
		},
	})
	gui.g.SetTerminalInputHandler(func(input []byte) { self.client.Feed(input) })
	gui.g.OnDrawn = self.publish
	self.client.Start()

	return self
}

func (self *semantics) suspend() {
	if self != nil {
		self.client.Suspend()
	}
}

func (self *semantics) resume() {
	if self != nil {
		self.client.Resume()
	}
}

func (self *semantics) close() {
	if self == nil {
		return
	}
	self.gui.g.OnDrawn = nil
	self.client.Close()
}

func (self *semantics) publish() {
	if !self.client.Wanted() || self.gui.State == nil || !self.gui.State.ViewsSetup {
		return
	}

	builder := newSemanticTreeBuilder(self.gui)
	tree := builder.build()
	self.handlers = builder.handlers

	message := ""
	if err := self.client.Publish(tree); err != nil {
		message = err.Error()
	}
	if message != "" && message != self.lastError {
		self.gui.c.Log.Errorf("can't publish the semantic tree: %s", message)
	}
	self.lastError = message
}

func (self *semantics) handleAction(action osc508.Action) error {
	if handler, ok := self.handlers[action.Key]; ok {
		return handler(action)
	}
	return nil
}

// semanticTreeBuilder makes one tree. Use it on the UI thread.
type semanticTreeBuilder struct {
	gui      *Gui
	handlers map[string]semanticHandler
	keys     map[string]bool

	current types.Context
	focus   string
	// Whether a popup has the focus, in which case the views behind it are there
	// to read but can't be acted on.
	popupFocused bool
}

func newSemanticTreeBuilder(gui *Gui) *semanticTreeBuilder {
	return &semanticTreeBuilder{
		gui:          gui,
		handlers:     map[string]semanticHandler{},
		keys:         map[string]bool{},
		current:      gui.c.Context().Current(),
		popupFocused: gui.helpers.Confirmation.IsPopupPanelFocused(),
	}
}

func (self *semanticTreeBuilder) build() osc508.Tree {
	root := &osc508.Element{Key: "lazygit", Role: osc508.RoleGroup, Label: self.gui.c.Git().RepoPaths.RepoName()}
	width, height := self.gui.g.Size()
	root.Bounds = self.cells(0, 0, width, height)

	add := func(elements ...*osc508.Element) {
		root.Children = append(root.Children, lo.Compact(elements)...)
	}

	if self.gui.Views.Limit.Visible {
		add(self.text("limit", self.gui.Views.Limit.Title))
		return osc508.Tree{Root: root}
	}

	for _, window := range self.gui.helpers.Window.SideWindows() {
		add(self.sideWindow(window))
	}
	for _, window := range []string{"main", "secondary"} {
		add(self.contentView(self.gui.helpers.Window.TopViewInWindow(window, false), osc508.RoleDocument))
	}
	add(self.contentView(self.gui.Views.Extras, osc508.RoleLog))
	add(self.searchPrompt(), self.modeInformation(), self.keybindingHints())
	add(self.commitPanel(), self.menu(), self.prompt(), self.confirmation())
	// Always there, because it is the change of its text that gets announced
	add(self.appStatus())

	return osc508.Tree{Root: root, Focus: self.focus}
}

// key makes sure that no two elements get the same key. Most keys are unique
// already, but a reflog for example can have the same commit several times.
func (self *semanticTreeBuilder) key(key string) string {
	unique := key
	for n := 2; self.keys[unique]; n++ {
		unique = key + "#" + strconv.Itoa(n)
	}
	self.keys[unique] = true
	return unique
}

func (self *semanticTreeBuilder) on(element *osc508.Element, handler semanticHandler, actions ...osc508.ActionName) {
	element.Actions = append(element.Actions, actions...)
	self.handlers[element.Key] = handler
}

func (self *semanticTreeBuilder) isCurrent(view *gocui.View) bool {
	return self.current.GetViewName() == view.Name()
}

func (self *semanticTreeBuilder) text(key string, text string) *osc508.Element {
	return &osc508.Element{Key: self.key(key), Role: osc508.RoleText, Label: text}
}

// sideWindow is the panel that a side window is showing, inside a group with the
// panel's tabs if there are any.
func (self *semanticTreeBuilder) sideWindow(window string) *osc508.Element {
	view := self.gui.helpers.Window.TopViewInWindow(window, false)
	if view == nil {
		return nil
	}
	ctx, ok := self.gui.helpers.View.ContextForView(view.Name())
	if !ok {
		return nil
	}

	var panel *osc508.Element
	if listContext, ok := ctx.(types.IListContext); ok {
		panel = self.list(listContext, osc508.RoleListbox)
	} else if view == self.gui.Views.Status {
		panel = self.statusPanel()
	} else {
		panel = self.contentView(view, osc508.RoleGroup)
	}

	if len(view.Tabs) < 2 {
		return panel
	}

	return &osc508.Element{
		Key:      self.key("window:" + window),
		Role:     osc508.RoleGroup,
		Label:    view.Tabs[view.TabIndex],
		Children: []*osc508.Element{self.tabs(view, window), panel},
		Bounds:   self.frameBounds(view),
	}
}

func (self *semanticTreeBuilder) tabs(view *gocui.View, window string) *osc508.Element {
	tabs := &osc508.Element{Key: self.key("tabs:" + window), Role: osc508.RoleTabList}
	x0, y0, _, _ := view.Dimensions()
	// A title too long for the frame is cut short before its corner
	columns := view.TabColumns()
	for i, column := range columns {
		columns[i][1] = max(min(column[0]+column[1], view.Width()-2)-column[0], 0)
	}
	end := 0
	if len(columns) > 0 {
		end = columns[0][0]
		for _, column := range columns {
			if column[1] > 0 {
				end = column[0] + column[1]
			}
		}
		tabs.Bounds = self.cells(x0+columns[0][0], y0, end-columns[0][0], 1)
	}
	for i, title := range view.Tabs {
		tab := &osc508.Element{
			Key:      self.key(fmt.Sprintf("tab:%s:%d", window, i)),
			Role:     osc508.RoleTab,
			Label:    title,
			Selected: osc508.StateOf(i == view.TabIndex),
			Pos:      i + 1,
			Size:     len(view.Tabs),
		}
		if i < len(columns) && columns[i][1] > 0 {
			tab.Bounds = self.cells(x0+columns[i][0], y0, columns[i][1], 1)
		} else {
			// Not drawn, but it can still be clicked, so it's where the titles are
			// cut short. That doesn't cover the tabs that are drawn.
			start := min(end, view.Width()-2)
			tab.Bounds = self.cells(x0+start, y0, view.Width()-start, 1)
		}
		if !self.popupFocused {
			self.on(tab, func(osc508.Action) error {
				if self.gui.helpers.Confirmation.IsPopupPanelFocused() {
					return nil
				}
				return self.gui.onViewTabClick(window, i)
			}, osc508.ActionClick)
		}
		tabs.Children = append(tabs.Children, tab)
	}

	return tabs
}

// statusPanel says in words what the status panel does with arrows.
func (self *semanticTreeBuilder) statusPanel() *osc508.Element {
	view := self.gui.Views.Status
	panel := self.contentView(view, osc508.RoleGroup)
	branch := self.gui.helpers.Refs.GetCheckedOutRef()
	if panel == nil || branch == nil {
		return panel
	}

	repoName := self.gui.c.Git().RepoPaths.RepoName()
	workingTreeState := ""
	if state := self.gui.c.Git().Status.WorkingTreeState(); state.Any() {
		workingTreeState = state.LowerCaseTitle(self.gui.c.Tr)
	}
	operation := self.gui.c.State().GetItemOperation(branch)
	label := branchElement(branch, operation, nil, self.gui.c.Tr).Label
	text := self.text(panel.Key+":text", joinLabel(repoName, label, workingTreeState))
	text.Bounds = self.lineBounds(view, 0)
	panel.Children = []*osc508.Element{text}
	if self.isCurrent(view) {
		self.focus = text.Key
	}
	return panel
}

// list is a list panel with the items that are on screen. Each item says where
// it is in the whole list.
func (self *semanticTreeBuilder) list(ctx types.IListContext, role osc508.Role) *osc508.Element {
	view := ctx.GetView()
	items := self.itemsOf(ctx)
	if items.tree {
		role = osc508.RoleTree
	}
	list := &osc508.Element{
		Key:             self.key("view:" + view.Name()),
		Role:            role,
		Label:           viewTitle(view),
		Description:     view.Subtitle,
		Multiselectable: ctx.RangeSelectEnabled(),
		Bounds:          self.viewBounds(view),
	}

	isCurrent := self.isCurrent(view)
	if isCurrent {
		self.focus = list.Key
	}
	if !self.popupFocused || isCurrent {
		self.on(list, func(action osc508.Action) error {
			if action.Name != osc508.ActionClick {
				return self.scroll(ctx, action.Name)
			}
			if !self.gui.helpers.Confirmation.IsPopupPanelFocused() && !self.gui.c.Context().IsCurrent(ctx) {
				self.gui.c.Context().Push(ctx, types.OnFocusOpts{})
			}
			return nil
		}, osc508.ActionScrollUp, osc508.ActionScrollDown, osc508.ActionClick)
	}

	length := ctx.GetList().Len()
	selected := ctx.GetList().GetSelectedLineIdx()
	rangeStart, rangeEnd := ctx.GetList().GetSelectionRange()

	var unset osc508.Role
	for i, text := range view.VisibleLines() {
		viewLine := view.OriginY() + i
		index := ctx.ViewIndexToModelIndex(viewLine)
		if index >= length || ctx.ModelIndexToViewIndex(index) != viewLine {
			// A section header, or a line of a menu's prompt
			if text := osc508.OneLine(text); text != "" {
				header := self.text(fmt.Sprintf("%s:header:%s", list.Key, text), text)
				header.Bounds = self.lineBounds(view, i)
				list.Children = append(list.Children, header)
			}
			continue
		}

		item := items.element(index)
		if item.Label == "" {
			item.Label = osc508.OneLine(text)
		}
		itemKey := item.Key
		item.Key = self.key(list.Key + ":" + itemKey)
		item.Pos, item.Size = index+1, length
		item.Bounds = self.lineBounds(view, i)
		item.Selected = osc508.StateOf(index >= rangeStart && index <= rangeEnd)
		if item.Role == unset {
			item.Role = osc508.RoleOption
		}
		if isCurrent && index == selected {
			self.focus = item.Key
		}
		if !self.popupFocused || isCurrent {
			self.on(item, func(action osc508.Action) error {
				// The list may have changed since the tree was made
				items := self.itemsOf(ctx)
				if index >= ctx.GetList().Len() || items.element(index).Key != itemKey {
					return nil
				}
				if action.Name == osc508.ActionExpand || action.Name == osc508.ActionCollapse {
					if (action.Name == osc508.ActionCollapse) != (items.element(index).Expanded == osc508.True) {
						return nil
					}
					items.toggle(index)
					self.gui.c.PostRefreshUpdate(ctx)
					return nil
				}
				if menu, ok := ctx.(*context.MenuContext); ok {
					// A mouse click only selects, but clicking a menu item through
					// a screen reader means choosing it
					menu.SetSelection(index)
					return menu.OnMenuPress(menu.GetSelected())
				}
				return self.gui.g.ClickViewLine(view, ctx.ModelIndexToViewIndex(index))
			}, osc508.ActionClick)
			if item.Expanded == osc508.True {
				item.Actions = append(item.Actions, osc508.ActionCollapse)
			} else if item.Expanded == osc508.False {
				item.Actions = append(item.Actions, osc508.ActionExpand)
			}
		}
		list.Children = append(list.Children, item)
	}

	return list
}

// scroll scrolls a list by a page, without moving the selection.
func (self *semanticTreeBuilder) scroll(ctx types.IListContext, action osc508.ActionName) error {
	view := ctx.GetView()
	page := max(view.InnerHeight()-1, 1)
	if action == osc508.ActionScrollUp {
		view.ScrollUp(page)
	} else {
		view.ScrollDown(page)
	}
	if ctx.RenderOnlyVisibleLines() {
		ctx.RenderAfterLayout()
	}
	return nil
}

// The most lines of a change that are read out at once. A whole new file is one
// change, and the user can go through its lines one by one instead.
const maxLinesOfChange = 10

// contentView is a view of lines that aren't items of a list, such as a diff. If
// there is a selection in it, it is a list of lines as long as it has the focus.
// When the user is selecting whole changes, the selected one is a single item.
func (self *semanticTreeBuilder) contentView(view *gocui.View, role osc508.Role) *osc508.Element {
	if view == nil || !view.Visible || view.InnerHeight() <= 0 {
		return nil
	}

	element := &osc508.Element{
		Key:         self.key("view:" + view.Name()),
		Role:        role,
		Label:       viewTitle(view),
		Description: view.Subtitle,
		Bounds:      self.viewBounds(view),
	}

	isCurrent := self.isCurrent(view)
	if isCurrent {
		self.focus = element.Key
	}
	selectable := isCurrent && view.Highlight
	if selectable {
		element.Role = osc508.RoleListbox
		element.Multiselectable = true
	}
	actionable := !self.popupFocused || isCurrent
	if actionable {
		self.on(element, func(action osc508.Action) error {
			page := max(view.InnerHeight()-1, 1)
			switch action.Name {
			case osc508.ActionScrollUp:
				view.ScrollUp(page)
			case osc508.ActionScrollDown:
				view.ScrollDown(page)
				if manager := self.gui.getViewBufferManagerForView(view); manager != nil {
					manager.ReadLines(view.OriginY() + view.Height())
				}
			case osc508.ActionClick:
				return self.gui.g.ClickViewLine(view, view.OriginY())
			default:
			}
			return nil
		}, osc508.ActionScrollUp, osc508.ActionScrollDown, osc508.ActionClick)
	}

	start, end := view.SelectedLineRange()
	height := view.ViewLinesHeight()
	if last := min(view.OriginY()+view.InnerHeight(), height); !selectable && height > view.InnerHeight() {
		// Lines that are a list say where they are themselves
		position := utils.ResolvePlaceholderString(self.gui.c.Tr.Semantics.VisibleLines, map[string]string{
			"first": strconv.Itoa(view.OriginY() + 1),
			"last":  strconv.Itoa(last),
			"total": strconv.Itoa(height),
		})
		element.Description = joinLabel(view.Subtitle, position)
	}
	visibleLines := view.VisibleLines()
	var lineKeys []string
	var change *osc508.Element
	if selectable {
		change = self.selectedChange(view, element.Key)
		lineKeys = self.lineKeys(element.Key, view.ViewBufferLines(), max(view.OriginY(), 0), len(visibleLines))
	}
	for i, text := range visibleLines {
		lineIndex := view.OriginY() + i
		if change != nil && lineIndex >= start && lineIndex <= end {
			// It takes the place of the first of its lines that's on screen
			if change.Pos == 0 {
				change.Pos, change.Size = start+1, height
				change.Bounds = self.lineBounds(view, i)
				self.focus = change.Key
				self.on(change, func(osc508.Action) error {
					return self.gui.g.ClickViewLine(view, lineIndex)
				}, osc508.ActionClick)
				element.Children = append(element.Children, change)
			} else if change.Bounds != nil {
				change.Bounds.Rows++
			}
			continue
		}
		text = strings.TrimRight(utils.Decolorise(text), " ")
		if !selectable {
			if strings.TrimSpace(text) != "" {
				line := self.text(fmt.Sprintf("%s:%d", element.Key, lineIndex), text)
				line.Bounds = self.lineBounds(view, i)
				element.Children = append(element.Children, line)
			}
			continue
		}

		if strings.TrimSpace(text) == "" {
			text = self.gui.c.Tr.Semantics.EmptyLine
		}
		line := &osc508.Element{
			Key:      self.key(lineKeys[i]),
			Role:     osc508.RoleOption,
			Label:    text,
			Selected: osc508.StateOf(lineIndex >= start && lineIndex <= end),
			Pos:      lineIndex + 1,
			Size:     height,
			Bounds:   self.lineBounds(view, i),
		}
		if lineIndex == view.SelectedLineIdx() {
			self.focus = line.Key
		}
		self.on(line, func(osc508.Action) error {
			return self.gui.g.ClickViewLine(view, lineIndex)
		}, osc508.ActionClick)
		element.Children = append(element.Children, line)
	}

	return element
}

// selectedChange is the change that's selected in a diff, with the text of all its
// lines, or nil if the user is selecting lines. As one item it's read out whole,
// where a screen reader would only read the line with the cursor. It also has
// another key than that line has on its own, so switching between changes and
// lines moves the focus, and the user hears which it is now.
func (self *semanticTreeBuilder) selectedChange(view *gocui.View, prefix string) *osc508.Element {
	pane, ok := self.current.(types.DiffPaneContext)
	if !ok || pane.DiffSelectState().Mode != types.DiffSelectModeHunk {
		return nil
	}
	start, end, ok := view.SelectedBufferLineRange()
	bufferLines := view.BufferLines()
	if !ok || end >= len(bufferLines) {
		return nil
	}

	tr := self.gui.c.Tr.Semantics
	lines := lo.Map(bufferLines[start:end+1], func(line string, _ int) string {
		line = strings.TrimRight(utils.Decolorise(line), " ")
		return lo.Ternary(strings.TrimSpace(line) == "", tr.EmptyLine, line)
	})
	count := func(text string, n int) string {
		return utils.ResolvePlaceholderString(text, map[string]string{"count": strconv.Itoa(n)})
	}
	parts := append([]string{lo.Ternary(len(lines) == 1, tr.ChangeOfOneLine, count(tr.ChangeOfLines, len(lines)))}, lines...)
	if more := len(lines) - maxLinesOfChange; more > 0 {
		parts = append(parts[:maxLinesOfChange+1], count(tr.MoreLines, more))
	}

	firstLine, _ := view.SelectedLineRange()
	return &osc508.Element{
		Key:      self.key(self.lineKeys(prefix+":change", view.ViewBufferLines(), firstLine, 1)[0] + "\n" + strings.Join(lines, "\n")),
		Role:     osc508.RoleOption,
		Label:    joinLabel(parts...),
		Selected: osc508.True,
	}
}

// lineKeys returns the keys of the count lines from start on. They're named after
// their text, and not their number: when a line is staged or discarded the next one
// takes its number, and with the same key it would pass for the same line. Lines
// with the same text are counted from the top of the view, whether they're on the
// screen or not, so that scrolling doesn't change their keys.
func (self *semanticTreeBuilder) lineKeys(prefix string, lines []string, start int, count int) []string {
	seen := map[string]int{}
	keys := make([]string, count)
	for i := range min(start+count, len(lines)) {
		text := strings.TrimRight(lines[i], " ")
		seen[text]++
		if i >= start {
			keys[i-start] = fmt.Sprintf("%s:line:%d:%s", prefix, seen[text], text)
		}
	}
	return keys
}

// textInput is an editable view without anything to do to it.
func (self *semanticTreeBuilder) textInput(view *gocui.View, label string) *osc508.Element {
	cursor := view.TextArea.GetCursorIndex()
	field := &osc508.Element{
		Key:       self.key("view:" + view.Name()),
		Role:      osc508.RoleTextbox,
		Label:     label,
		Value:     view.TextArea.GetUnwrappedContent(),
		Secret:    view.Mask != "",
		Selection: osc508.Caret(cursor),
		Bounds:    self.viewBounds(view),
	}
	if self.isCurrent(view) {
		self.focus = field.Key
	}
	return field
}

// textField is an editable view that has its cursor and its text set. changed is
// called after its text was set, with the new text in the view.
func (self *semanticTreeBuilder) textField(view *gocui.View, label string, changed func()) *osc508.Element {
	field := self.textInput(view, label)
	self.on(field, func(action osc508.Action) error {
		if !view.Visible {
			return nil
		}
		switch action.Name {
		case osc508.ActionClick:
			return self.gui.g.ClickViewLine(view, 0)
		case osc508.ActionSetSelection:
			view.TextArea.SetCursorIndex(action.Selection.Focus)
			view.RenderTextArea()
		case osc508.ActionSetValue:
			text := strings.ReplaceAll(action.Value, "\r\n", "\n")
			if !field.Multiline {
				text = pastedTextAsSingleLine(text)
			}
			view.TextArea.Clear()
			view.TextArea.TypeString(text)
			view.RenderTextArea()
			changed()
		default:
		}
		return nil
	}, osc508.ActionSetValue)
	if !field.Secret {
		field.Actions = append(field.Actions, osc508.ActionSetSelection)
	}
	return field
}

// button is a button of a popup. It isn't drawn, so it's on the bottom edge of the
// popup's view, where it doesn't cover any text.
func (self *semanticTreeBuilder) button(view *gocui.View, key string, label string, press func() error) *osc508.Element {
	x0, _, _, y1 := view.Dimensions()
	button := &osc508.Element{
		Key:    self.key(key),
		Role:   osc508.RoleButton,
		Label:  label,
		Bounds: self.cells(x0, y1, view.Width(), 1),
	}
	self.on(button, func(osc508.Action) error { return press() }, osc508.ActionClick)
	return button
}

func (self *semanticTreeBuilder) searchPrompt() *osc508.Element {
	view := self.gui.Views.Search
	if !view.Visible || view.InnerWidth() <= 0 {
		return nil
	}

	label := osc508.OneLine(self.gui.Views.SearchPrefix.Buffer())
	if !self.isCurrent(view) {
		// The prompt's place is now taken by what was found, if anything
		if self.gui.State.SearchState.Context == nil {
			return nil
		}
		text := strings.TrimSpace(label + " " + osc508.OneLine(view.Buffer()))
		return &osc508.Element{Key: self.key("searchStatus"), Role: osc508.RoleStatus, Label: text, Bounds: self.viewBounds(view)}
	}

	field := self.textField(view, strings.TrimSuffix(label, ":"), func() {
		self.gui.helpers.Search.OnPromptContentChanged(view.TextArea.GetContent())
	})
	field.Role = osc508.RoleSearchbox
	return field
}

// modeInformation says which mode lazygit is in, such as diffing or filtering.
func (self *semanticTreeBuilder) modeInformation() *osc508.Element {
	if _, ok := self.gui.helpers.Mode.GetActiveMode(); !ok {
		return nil
	}
	return &osc508.Element{
		Key:    self.key("mode"),
		Role:   osc508.RoleStatus,
		Label:  osc508.OneLine(self.gui.Views.Information.Buffer()),
		Bounds: self.viewBounds(self.gui.Views.Information),
	}
}

func (self *semanticTreeBuilder) keybindingHints() *osc508.Element {
	view := self.gui.Views.Options
	text := osc508.OneLine(view.Buffer())
	if !view.Visible || text == "" {
		return nil
	}
	options := self.text("options", text)
	options.Bounds = self.viewBounds(view)
	return options
}

func (self *semanticTreeBuilder) appStatus() *osc508.Element {
	message, isError := self.gui.helpers.AppStatus.GetStatusMessage()
	status := &osc508.Element{
		Key:   self.key("appStatus"),
		Role:  osc508.RoleStatus,
		Label: utils.Decolorise(message),
	}
	if isError {
		status.Live = osc508.LiveAssertive
	} else if self.gui.helpers.AppStatus.HasOnlyLowPriorityStatus() {
		// It's there to be read, but the user didn't ask for it. The first
		// automatic fetch starts when the user closes the welcome message, and
		// announcing it would interrupt the item that they land on.
		status.Live = osc508.LiveOff
	}
	return status
}

func (self *semanticTreeBuilder) commitPanel() *osc508.Element {
	summary, description := self.gui.Views.CommitMessage, self.gui.Views.CommitDescription
	if !summary.Visible {
		return nil
	}

	changed := self.gui.c.Contexts().CommitMessage.RenderSubtitle
	dialog := &osc508.Element{Key: self.key("commitPanel"), Role: osc508.RoleDialog, Label: viewTitle(summary)}
	if summaryBounds, descriptionBounds := self.frameBounds(summary), self.frameBounds(description); summaryBounds != nil && descriptionBounds != nil {
		bottom := descriptionBounds.Row + descriptionBounds.Rows
		dialog.Bounds = &osc508.Bounds{Col: summaryBounds.Col, Row: summaryBounds.Row, Cols: summaryBounds.Cols, Rows: bottom - summaryBounds.Row}
	}

	summaryField := self.textField(summary, viewTitle(summary), changed)
	descriptionField := self.textField(description, viewTitle(description), changed)
	descriptionField.Multiline = true
	descriptionField.Description = description.Subtitle

	dialog.Children = []*osc508.Element{summaryField, descriptionField}
	if current := self.current.GetViewName(); current == summary.Name() || current == description.Name() {
		dialog.Children = append(dialog.Children,
			self.button(description, "commitPanel:confirm", self.gui.c.Tr.Confirm, func() error {
				if !summary.Visible {
					return nil
				}
				return self.gui.helpers.Commits.HandleCommitConfirm()
			}),
			self.button(description, "commitPanel:cancel", self.gui.c.Tr.Cancel, func() error {
				if summary.Visible {
					self.gui.helpers.Commits.CloseCommitMessagePanel()
				}
				return nil
			}))
	}
	return dialog
}

func (self *semanticTreeBuilder) menu() *osc508.Element {
	view := self.gui.Views.Menu
	if !view.Visible {
		return nil
	}

	menu := self.list(self.gui.State.Contexts.Menu, osc508.RoleMenu)
	if !self.gui.State.Contexts.Menu.FilterAsYouType() {
		return menu
	}

	// Once the filter row is there, typing goes to it while the selection stays in
	// the menu. The focus is then on the filter, or a screen reader would not echo
	// what the user types. It goes to an item when the user does, until they are
	// back at the filter, because VoiceOver only leaves an item when the focus
	// does. Until the row is there most keys drive the menu.
	input := self.gui.Views.MenuFilter
	filter := self.textInput(input, strings.TrimSuffix(osc508.OneLine(self.gui.c.Tr.FilterPrefixMenu), ":"))
	filter.Role = osc508.RoleCombobox
	if self.gui.State.Contexts.Menu.FilterStarted() && self.isCurrent(view) {
		self.focus = filter.ConnectList(menu, self.focus, self.gui.State.Contexts.Menu.AtItem())
	} else {
		filter.ConnectList(menu, "", false)
	}
	self.on(filter, func(action osc508.Action) error {
		if !view.Visible {
			return nil
		}
		input.TextArea.Clear()
		input.TextArea.TypeString(pastedTextAsSingleLine(action.Value))
		input.RenderTextArea()
		self.gui.onMenuFilterContentChanged(input.TextArea.GetContent())
		return nil
	}, osc508.ActionSetValue)

	return &osc508.Element{
		Key:      self.key("menuPanel"),
		Role:     osc508.RoleDialog,
		Label:    viewTitle(view),
		Children: []*osc508.Element{filter, menu},
		Bounds:   self.frameBounds(view),
	}
}

func (self *semanticTreeBuilder) prompt() *osc508.Element {
	view := self.gui.Views.Prompt
	if !view.Visible {
		return nil
	}

	dialog := &osc508.Element{Key: self.key("promptPanel"), Role: osc508.RoleDialog, Label: viewTitle(view), Bounds: self.frameBounds(view)}
	field := self.textField(view, viewTitle(view), func() {
		self.gui.onPromptContentChanged(view)
	})
	dialog.Children = append(dialog.Children, field)
	if self.gui.Views.Suggestions.Visible {
		suggestions := self.list(self.gui.State.Contexts.Suggestions, osc508.RoleListbox)
		dialog.Children = append(dialog.Children, suggestions)
		// Enter takes the text and not a suggestion, so none of them is current
		// until the user goes to the list
		field.Role = osc508.RoleCombobox
		field.ConnectList(suggestions, "", false)
	}
	state := &self.gui.State.Contexts.Prompt.State
	dialog.Children = append(dialog.Children, self.confirmAndCancel(view, state)...)
	return dialog
}

func (self *semanticTreeBuilder) confirmation() *osc508.Element {
	view := self.gui.Views.Confirmation
	if !view.Visible {
		return nil
	}

	// The whole message, even if it doesn't fit on screen
	message := self.text("confirmation:message", osc508.OneLine(view.Buffer()))
	message.Bounds = self.viewBounds(view)
	if self.isCurrent(view) {
		self.focus = message.Key
	}
	dialog := &osc508.Element{
		Key:         self.key("confirmationPanel"),
		Role:        osc508.RoleAlertDialog,
		Label:       viewTitle(view),
		DescribedBy: []string{message.Key},
		Children:    []*osc508.Element{message},
		Bounds:      self.frameBounds(view),
	}
	state := &self.gui.State.Contexts.Confirmation.State
	dialog.Children = append(dialog.Children, self.confirmAndCancel(view, state)...)
	return dialog
}

func (self *semanticTreeBuilder) confirmAndCancel(view *gocui.View, state *context.ConfirmationContextState) []*osc508.Element {
	if !self.isCurrent(view) {
		return nil
	}

	// An action that arrives after the popup was replaced by another must not
	// answer that one. Each popup has its own options.
	opts := self.gui.State.GetCurrentPopupOpts()
	ifStillOpen := func(press func() error) func() error {
		return func() error {
			if !view.Visible || self.gui.State.GetCurrentPopupOpts() != opts || press == nil {
				return nil
			}
			return press()
		}
	}

	return []*osc508.Element{
		self.button(view, view.Name()+":confirm", self.gui.c.Tr.Confirm, ifStillOpen(state.OnConfirm)),
		self.button(view, view.Name()+":cancel", self.gui.c.Tr.Cancel, ifStillOpen(state.OnClose)),
	}
}

func viewTitle(view *gocui.View) string {
	if view.Title == "" && view.TabIndex < len(view.Tabs) {
		return view.Tabs[view.TabIndex]
	}
	return osc508.OneLine(view.Title)
}

// cells is the part of the screen from column x and row y, w columns wide and h
// rows high, or nil if none of it is on screen. Terminals use it to show where
// the element that a screen reader is on is.
func (self *semanticTreeBuilder) cells(x, y, w, h int) *osc508.Bounds {
	width, height := self.gui.g.Size()
	x0, y0 := max(x, 0), max(y, 0)
	x1, y1 := min(x+w, width), min(y+h, height)
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	return &osc508.Bounds{Col: x0, Row: y0, Cols: x1 - x0, Rows: y1 - y0}
}

// viewBounds is where a view's text goes, inside its frame.
func (self *semanticTreeBuilder) viewBounds(view *gocui.View) *osc508.Bounds {
	x0, y0, _, _ := view.Dimensions()
	return self.cells(x0+1, y0+1, view.InnerWidth(), view.InnerHeight())
}

// frameBounds is a view with its frame, as for a dialog.
func (self *semanticTreeBuilder) frameBounds(view *gocui.View) *osc508.Bounds {
	x0, y0, _, _ := view.Dimensions()
	return self.cells(x0, y0, view.Width(), view.Height())
}

// lineBounds is the row of the view that shows its i-th visible line.
func (self *semanticTreeBuilder) lineBounds(view *gocui.View, i int) *osc508.Bounds {
	if i < 0 || i >= view.InnerHeight() {
		return nil
	}
	x0, y0, _, _ := view.Dimensions()
	return self.cells(x0+1, y0+1+i, view.InnerWidth(), 1)
}
