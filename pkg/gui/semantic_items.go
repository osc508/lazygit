package gui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/jesseduffield/lazygit/pkg/commands/git_commands"
	"github.com/jesseduffield/lazygit/pkg/commands/models"
	"github.com/jesseduffield/lazygit/pkg/commands/patch"
	"github.com/jesseduffield/lazygit/pkg/config"
	"github.com/jesseduffield/lazygit/pkg/gui/context"
	"github.com/jesseduffield/lazygit/pkg/gui/filetree"
	"github.com/jesseduffield/lazygit/pkg/gui/presentation"
	"github.com/jesseduffield/lazygit/pkg/gui/types"
	"github.com/jesseduffield/lazygit/pkg/i18n"
	"github.com/jesseduffield/lazygit/pkg/utils"
	osc508 "github.com/osc508/go"
	"github.com/samber/lo"
)

// semanticItems describes the items of a list. What a list shows with colors,
// symbols and columns, it says in words.
type semanticItems struct {
	// Whether the items form a tree
	tree bool
	// element returns the item at a model index, with a key that belongs to the
	// item rather than to its index. If it has no label, the text of its row has
	// to do.
	element func(index int) *osc508.Element
	// toggle expands or collapses an item that is one or the other
	toggle func(index int)
}

func (self *semanticTreeBuilder) itemsOf(ctx types.IListContext) semanticItems {
	tr := self.gui.c.Tr

	switch ctx := ctx.(type) {
	case *context.WorkingTreeContext:
		return semanticItems{
			tree: ctx.InTreeMode(),
			element: func(index int) *osc508.Element {
				return fileElement(ctx.FileTreeViewModel, index, self.gui.State.Model.Submodules, tr)
			},
			toggle: func(index int) { ctx.ToggleCollapsed(ctx.Get(index).GetInternalPath()) },
		}
	case *context.CommitFilesContext:
		return semanticItems{
			tree:    ctx.InTreeMode(),
			element: func(index int) *osc508.Element { return self.commitFileElement(ctx, index) },
			toggle:  func(index int) { ctx.ToggleCollapsed(ctx.Get(index).GetInternalPath()) },
		}
	case interface{ GetItems() []*models.Commit }:
		copied := self.gui.State.Modes.CherryPicking.SelectedHashSet()
		return itemElements(ctx.GetItems(), func(commit *models.Commit) *osc508.Element {
			return commitElement(commit, copied.Includes(commit.Hash()), tr)
		})
	case interface{ GetItems() []*models.Branch }:
		return itemElements(ctx.GetItems(), func(branch *models.Branch) *osc508.Element {
			operation := self.gui.c.State().GetItemOperation(branch)
			return branchElement(branch, operation, self.gui.State.Model.Worktrees, tr)
		})
	case interface{ GetItems() []*models.Remote }:
		return itemElements(ctx.GetItems(), func(remote *models.Remote) *osc508.Element {
			return &osc508.Element{Key: remote.ID()}
		})
	case interface{ GetItems() []*models.RemoteBranch }:
		return itemElements(ctx.GetItems(), func(branch *models.RemoteBranch) *osc508.Element {
			return &osc508.Element{Key: branch.ID(), Label: branch.Name}
		})
	case interface{ GetItems() []*models.Tag }:
		return itemElements(ctx.GetItems(), func(tag *models.Tag) *osc508.Element {
			operation := presentation.ItemOperationToString(self.gui.c.State().GetItemOperation(tag), tr)
			return &osc508.Element{Key: tag.ID(), Label: joinLabel(tag.Name, operation), Description: tag.Message}
		})
	case interface{ GetItems() []*models.StashEntry }:
		return itemElements(ctx.GetItems(), func(entry *models.StashEntry) *osc508.Element {
			return &osc508.Element{Key: entry.Hash, Label: entry.Name, Description: entry.Recency}
		})
	case interface {
		GetItems() []*models.SubmoduleConfig
	}:
		return itemElements(ctx.GetItems(), func(submodule *models.SubmoduleConfig) *osc508.Element {
			return &osc508.Element{Key: submodule.ID(), Label: submodule.FullName()}
		})
	case interface{ GetItems() []*models.Worktree }:
		return itemElements(ctx.GetItems(), func(worktree *models.Worktree) *osc508.Element {
			return &osc508.Element{
				Key: worktree.ID(),
				Label: joinLabel(worktree.Name,
					lo.Ternary(worktree.IsCurrent, tr.Semantics.CurrentWorktree, ""),
					lo.Ternary(worktree.IsPathMissing, tr.Semantics.MissingWorktree, "")),
				Description: worktree.Branch,
			}
		})
	case interface{ GetItems() []*types.Suggestion }:
		return itemElements(ctx.GetItems(), func(suggestion *types.Suggestion) *osc508.Element {
			return &osc508.Element{Key: suggestion.ID(), Label: osc508.OneLine(suggestion.Label)}
		})
	case *context.MenuContext:
		items := ctx.GetItems()
		return semanticItems{element: func(index int) *osc508.Element {
			tooltip := self.gui.helpers.Confirmation.TooltipForMenuItem(items[index])
			return menuItemElement(items[index], index, tooltip, tr)
		}}
	}

	return semanticItems{element: func(index int) *osc508.Element {
		return &osc508.Element{Key: strconv.Itoa(index)}
	}}
}

func itemElements[T any](items []T, element func(T) *osc508.Element) semanticItems {
	return semanticItems{element: func(index int) *osc508.Element { return element(items[index]) }}
}

// joinLabel joins the parts that aren't empty, the most important ones first.
func joinLabel(parts ...string) string {
	return strings.Join(lo.Compact(parts), ", ")
}

func fileElement(tree *filetree.FileTreeViewModel, index int, submodules []*models.SubmoduleConfig, tr *i18n.TranslationSet) *osc508.Element {
	node := tree.Get(index)
	if node == nil {
		return &osc508.Element{Key: strconv.Itoa(index)}
	}

	element := treeElement(node.Raw(), tree.InTreeMode(), tree.GetVisualDepth(index), tree.IsCollapsed(node.GetInternalPath()))
	element.Label = joinLabel(
		element.Label,
		fileKind(node.File, submodules, tr),
		fileChange(node.File, tr),
		stagedState(node.GetHasStagedChanges(), node.GetHasUnstagedChanges(), tr),
	)
	return element
}

func (self *semanticTreeBuilder) commitFileElement(ctx *context.CommitFilesContext, index int) *osc508.Element {
	tr := self.gui.c.Tr
	node := ctx.Get(index)
	if node == nil {
		return &osc508.Element{Key: strconv.Itoa(index)}
	}

	inPatch := ""
	patchBuilder := self.gui.c.Git().Patch.PatchBuilder
	if patchBuilder.Active() && ctx.GetRef() != nil {
		status := func(file *models.CommitFile) patch.PatchStatus {
			return patchBuilder.GetFileStatus(file.Path, ctx.GetRef().RefName())
		}
		if node.EveryFile(func(file *models.CommitFile) bool { return status(file) == patch.WHOLE }) {
			inPatch = tr.Semantics.InPatch
		} else if node.SomeFile(func(file *models.CommitFile) bool { return status(file) != patch.UNSELECTED }) {
			inPatch = tr.Semantics.PartlyInPatch
		}
	}

	change, kind := "", ""
	if node.File != nil {
		change = changeInWords(node.File.ChangeStatus, node.File.PreviousPath, tr)
	} else {
		kind = tr.Semantics.Folder
	}
	element := treeElement(node.Raw(), ctx.InTreeMode(), ctx.GetVisualDepth(index), ctx.IsCollapsed(node.GetInternalPath()))
	element.Label = joinLabel(element.Label, kind, change, inPatch)
	return element
}

// treeElement describes a file or a folder by its name in a tree, and by its path
// in a flat list.
func treeElement[T any](node *filetree.Node[T], inTreeMode bool, depth int, collapsed bool) *osc508.Element {
	element := &osc508.Element{Key: node.GetInternalPath(), Label: node.GetPath()}
	if !inTreeMode {
		return element
	}

	element.Role = osc508.RoleTreeItem
	element.Level = depth + 1
	// A folder that has nothing but another folder in it shares its row
	components := strings.Split(node.GetPath(), "/")
	element.Label = strings.Join(components[max(len(components)-1-node.CompressionLevel, 0):], "/")
	if element.Label == "" || element.Label == "." {
		element.Label = "/"
	}
	if !node.IsFile() {
		element.Expanded = osc508.StateOf(!collapsed)
	}
	return element
}

func fileKind(file *models.File, submodules []*models.SubmoduleConfig, tr *i18n.TranslationSet) string {
	switch {
	case file == nil:
		return tr.Semantics.Folder
	case file.IsSubmodule(submodules):
		return tr.SubmoduleLabel
	case file.IsWorktree:
		return tr.WorktreeLabel
	default:
		return ""
	}
}

func fileChange(file *models.File, tr *i18n.TranslationSet) string {
	if file == nil {
		return ""
	}
	if file.HasMergeConflicts {
		return tr.Semantics.Conflict
	}
	// The change in the index, and where there is none, the one in the working tree
	return changeInWords(strings.TrimSpace(file.ShortStatus), file.PreviousPath, tr)
}

// changeInWords takes a status as git abbreviates it, of which only the first
// letter counts.
func changeInWords(status string, previousPath string, tr *i18n.TranslationSet) string {
	if status == "" {
		return ""
	}
	switch status[0] {
	case 'A':
		return tr.Semantics.Added
	case 'M':
		return tr.Semantics.Modified
	case 'D':
		return tr.Semantics.Deleted
	case 'R':
		return utils.ResolvePlaceholderString(tr.Semantics.Renamed, map[string]string{"path": previousPath})
	case 'C':
		return tr.Semantics.Copied
	case 'T':
		return tr.Semantics.TypeChanged
	case '?':
		return tr.Semantics.Untracked
	default:
		return ""
	}
}

func stagedState(staged bool, unstaged bool, tr *i18n.TranslationSet) string {
	switch {
	case staged && unstaged:
		return tr.Semantics.PartlyStaged
	case staged:
		return tr.Semantics.Staged
	case unstaged:
		return tr.Semantics.Unstaged
	default:
		return ""
	}
}

func commitElement(commit *models.Commit, copied bool, tr *i18n.TranslationSet) *osc508.Element {
	action := ""
	if commit.IsTODO() {
		action = commit.Action.String()
	}
	tags := ""
	if len(commit.Tags()) > 0 {
		tags = utils.ResolvePlaceholderString(tr.Semantics.Tags, map[string]string{"tags": strings.Join(commit.Tags(), ", ")})
	}
	status := ""
	if commit.Status == models.StatusUnpushed {
		status = tr.Semantics.Unpushed
	} else if commit.Status == models.StatusConflicted {
		status = tr.Semantics.Conflict
	}

	return &osc508.Element{
		Key: fmt.Sprintf("%s:%d:%s", commit.Hash(), commit.UnixTimestamp, commit.Name),
		Label: joinLabel(
			action,
			commit.Name,
			tags,
			status,
			lo.Ternary(commit.IsMerge(), tr.Semantics.MergeCommit, ""),
			lo.Ternary(copied, tr.Semantics.CopiedCommit, ""),
		),
		Description: joinLabel(commit.AuthorName, commit.ShortHash()),
	}
}

func branchElement(branch *models.Branch, operation types.ItemOperation, worktrees []*models.Worktree, tr *i18n.TranslationSet) *osc508.Element {
	count := func(template string, show bool, count string) string {
		if !show {
			return ""
		}
		return utils.ResolvePlaceholderString(template, map[string]string{"count": count})
	}
	worktreeName := ""
	if git_commands.CheckedOutByOtherWorktree(branch, worktrees) {
		if worktree, ok := git_commands.WorktreeForBranch(branch, worktrees); ok {
			worktreeName = utils.ResolvePlaceholderString(tr.Semantics.CheckedOutIn, map[string]string{"name": worktree.Name})
		}
	}

	return &osc508.Element{
		Key: branch.ID(),
		Label: joinLabel(
			lo.CoalesceOrEmpty(branch.DisplayName, branch.Name),
			lo.Ternary(branch.Head, tr.Semantics.CurrentBranch, ""),
			presentation.ItemOperationToString(operation, tr),
			count(tr.Semantics.Ahead, branch.IsAheadForPull(), branch.AheadForPull),
			count(tr.Semantics.Behind, branch.IsBehindForPull(), branch.BehindForPull),
			lo.Ternary(branch.UpstreamGone, tr.Semantics.UpstreamGone, ""),
			worktreeName,
		),
		Description: lo.Ternary(branch.Head, "", strings.TrimSpace(branch.Recency)),
		Busy:        operation != types.ItemOperationNone,
	}
}

func menuItemElement(item *types.MenuItem, index int, tooltip string, tr *i18n.TranslationSet) *osc508.Element {
	label := osc508.OneLine(strings.Join(item.LabelColumns, " "))
	key := ""
	if len(item.Keys) > 0 {
		key = utils.ResolvePlaceholderString(tr.Semantics.Keys, map[string]string{"key": config.LabelForKey(item.Keys[0])})
	}
	element := &osc508.Element{
		// Filtering a menu moves its items, but two of them can have the same label
		Key:         label,
		Role:        osc508.RoleMenuItem,
		Label:       label,
		Description: joinLabel(key, osc508.OneLine(tooltip)),
		Disabled:    item.DisabledReason != nil,
	}
	if label == "" {
		element.Key = strconv.Itoa(index)
	}
	if item.OpensMenu {
		element.HasPopup = osc508.PopupMenu
	}
	switch item.Widget {
	case types.MenuWidgetNone:
	case types.MenuWidgetRadioButtonSelected, types.MenuWidgetRadioButtonUnselected:
		element.Role = osc508.RoleMenuItemRadio
		element.Checked = osc508.StateOf(item.Widget == types.MenuWidgetRadioButtonSelected)
	case types.MenuWidgetCheckboxSelected, types.MenuWidgetCheckboxUnselected:
		element.Role = osc508.RoleMenuItemCheckbox
		element.Checked = osc508.StateOf(item.Widget == types.MenuWidgetCheckboxSelected)
	}
	return element
}
