package gui

import (
	"testing"

	"github.com/jesseduffield/lazygit/pkg/commands/models"
	"github.com/jesseduffield/lazygit/pkg/common"
	"github.com/jesseduffield/lazygit/pkg/gocui"
	"github.com/jesseduffield/lazygit/pkg/gui/filetree"
	"github.com/jesseduffield/lazygit/pkg/gui/types"
	"github.com/jesseduffield/lazygit/pkg/i18n"
	"github.com/jesseduffield/lazygit/pkg/utils"
	osc508 "github.com/osc508/go"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
)

func TestSemanticsFileElement(t *testing.T) {
	file := func(path string, status string) *models.File {
		file := &models.File{Path: path}
		models.SetStatusFields(file, status)
		return file
	}
	files := []*models.File{
		file("a/b/added", "A "),
		file("a/b/both", "MM"),
		file("conflict", "UU"),
		file("deleted", " D"),
		file("sub", " M"),
		file("untracked", "??"),
		file("z", "R "),
	}
	files[len(files)-1].PreviousPath = "y"

	tr := i18n.EnglishTranslationSet()
	submodules := []*models.SubmoduleConfig{{Name: "sub", Path: "sub"}}

	elements := func(showTree bool, collapse string) []*osc508.Element {
		tree := filetree.NewFileTreeViewModel(func() []*models.File { return files }, common.NewDummyCommon(), showTree)
		tree.SetTree()
		if collapse != "" {
			for i := range tree.Len() {
				if tree.Get(i).GetPath() == collapse {
					tree.ToggleCollapsed(tree.Get(i).GetInternalPath())
					break
				}
			}
		}
		return lo.Times(tree.Len(), func(i int) *osc508.Element {
			return fileElement(tree, i, submodules, tr)
		})
	}
	labels := func(elements []*osc508.Element) []string {
		return lo.Map(elements, func(element *osc508.Element, _ int) string { return element.Label })
	}

	assert.ElementsMatch(t, []string{
		"a/b/added, added, staged",
		"a/b/both, modified, partly staged",
		"conflict, merge conflict, unstaged",
		"deleted, deleted, unstaged",
		"sub, submodule, modified, unstaged",
		"untracked, untracked, unstaged",
		"z, renamed from y, staged",
	}, labels(elements(false, "")))

	tree := elements(true, "")
	assert.Subset(t, labels(tree), []string{"a/b, folder, partly staged", "added, added, staged"})
	for _, element := range tree {
		assert.Equal(t, osc508.RoleTreeItem, element.Role)
		if element.Label == "a/b, folder, partly staged" {
			assert.Equal(t, osc508.True, element.Expanded)
		}
		if element.Label == "added, added, staged" {
			assert.Equal(t, osc508.Unset, element.Expanded)
		}
	}

	collapsed := elements(true, "a/b")
	assert.NotContains(t, labels(collapsed), "added, added, staged")
	for _, element := range collapsed {
		if element.Label == "a/b, folder, partly staged" {
			assert.Equal(t, osc508.False, element.Expanded)
		}
	}
}

func TestSemanticsCommitElement(t *testing.T) {
	commit := models.NewCommit(&utils.StringPool{}, models.NewCommitOpts{
		Hash: "0123456789abcdef", Name: "Fix it", AuthorName: "Ada", Status: models.StatusUnpushed,
		Tags: []string{"v1", "v2"}, Parents: []string{"a", "b"},
	})

	element := commitElement(commit, true, i18n.EnglishTranslationSet())

	assert.Equal(t, "Fix it, tagged v1, v2, unpushed, merge, copied", element.Label)
	assert.Equal(t, "Ada, 01234567", element.Description)
}

func TestSemanticsBranchElement(t *testing.T) {
	tr := i18n.EnglishTranslationSet()
	branch := &models.Branch{
		Name: "main", Head: true, UpstreamRemote: "origin", UpstreamBranch: "main",
		AheadForPull: "2", BehindForPull: "1", Recency: "  *",
	}

	element := branchElement(branch, types.ItemOperationPushing, nil, tr)
	assert.Equal(t, "main, current branch, "+tr.PushingStatus+", 2 ahead, 1 behind", element.Label)
	assert.Empty(t, element.Description)
	assert.True(t, element.Busy)

	element = branchElement(&models.Branch{Name: "old", Recency: "3d"}, types.ItemOperationNone, nil, tr)
	assert.Equal(t, "old", element.Label)
	assert.Equal(t, "3d", element.Description)
	assert.False(t, element.Busy)
}

func TestSemanticsMenuItemElement(t *testing.T) {
	tr := i18n.EnglishTranslationSet()
	item := &types.MenuItem{
		LabelColumns:   []string{"\x1b[31mDiscard", "all"},
		Keys:           []gocui.Key{gocui.NewKeyRune('d')},
		DisabledReason: &types.DisabledReason{Text: "No"},
		Widget:         types.MakeMenuCheckBox(true),
	}

	element := menuItemElement(item, 0, "Disabled: No", tr)

	assert.Equal(t, osc508.RoleMenuItemCheckbox, element.Role)
	assert.Equal(t, "Discard all", element.Label)
	assert.Equal(t, "key d, Disabled: No", element.Description)
	assert.Equal(t, osc508.True, element.Checked)
	assert.True(t, element.Disabled)
	assert.Zero(t, element.HasPopup)

	submenu := menuItemElement(&types.MenuItem{Label: "More", LabelColumns: []string{"More..."}, OpensMenu: true}, 0, "", tr)
	assert.Equal(t, osc508.PopupMenu, submenu.HasPopup)
}
