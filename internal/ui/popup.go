// Package ui builds the clipboard history popup: a translucent panel with a
// search field, a scrollable history list with selection, and a footer.
package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// PopupState holds the UI state for the clipboard popup.
type PopupState struct {
	cx       *core.Scope
	store    *history.Store
	s        settings.Settings
	panel    *core.Window
	selector *base.Selection

	// Signals
	items    *core.Signal[[]history.Item]
	search   *core.Signal[string]
	visible  *core.Signal[bool]
}

// PopupPanel wraps the panel window and exposes Refresh/Toggle.
type PopupPanel struct {
	Window  *core.Window
	state   *PopupState
}

// Refresh reloads items from the store and updates the signal.
func (pp *PopupPanel) Refresh() {
	pp.state.Refresh()
}

// Toggle shows or hides the panel.
func (pp *PopupPanel) Toggle() {
	if pp.Window != nil {
		pp.Window.Toggle()
	}
}

// NewPopupPanel creates and opens (hidden) the popup panel.
// Returns a PopupPanel with Toggle and Refresh methods.
func NewPopupPanel(cx *core.Scope, store *history.Store, s settings.Settings) *PopupPanel {
	state := &PopupState{
		cx:       cx,
		store:    store,
		s:        s,
		selector: base.NewSelection(cx, false),
	}
	state.items = core.NewSignalFunc(cx, store.List(s.MaxItems), nil)
	state.search = core.NewSignal(cx, "")
	state.visible = core.NewSignal(cx, false)

	content := func(cx *core.Scope) core.Node {
		return state.buildContent(cx)
	}

	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:       core.Points(s.PopupWidth),
		Height:      core.Points(s.PopupHeight),
		FitContent:  true,
		Transparent: true,
		HideOnBlur:  true,
		Material:    core.WindowMaterialPopover,
	}, content)

	panel.Hide()
	state.panel = panel
	return &PopupPanel{Window: panel, state: state}
}

// Refresh reloads items from the store and updates the signal.
func (p *PopupState) Refresh() {
	p.items.Set(p.store.List(p.s.MaxItems))
}

// buildContent constructs the popup's view tree.
func (p *PopupState) buildContent(cx *core.Scope) core.Node {
	// Memo: filtered items derived from search + items signals
	filtered := core.NewMemoFunc(cx, func() []history.Item {
		q := p.search.Get()
		all := p.items.Get()
		if q == "" {
			return all
		}
		return filterItems(all, q, p.s.SearchMode)
	}, nil)

	return core.View{
		Class: "flex-1 flex-col overflow-hidden rounded-xl",
		Style: core.Style{
			Direction:      core.Column,
			FlexGrow:       1,
			CornerRadius:   12,
			Overflow:       core.Hidden,
			MinWidth:       core.Pt(320),
			MaxWidth:       core.Pt(450),
			MaxHeight:      core.Pt(800),
			BackdropFilters: []core.Filter{core.Blur(20)},
		},
		Children: []core.Node{
			p.buildHeader(cx),
			p.buildList(cx, filtered),
			p.buildFooter(cx),
		},
	}
}

// buildHeader creates the search bar at the top.
func (p *PopupState) buildHeader(cx *core.Scope) core.Node {
	headerChildren := []core.Node{}

	if p.s.ShowTitle {
		headerChildren = append(headerChildren, core.Text{
			Class:   "text-xs font-semibold text-neutral-400",
			Content: "Swallowpaste",
			Style:   core.Style{Margin: core.Symmetric(0, 8), AlignSelf: core.AlignCenter},
		})
	}

	searchInput := core.Input{
		Class:         "flex-1 h-6 text-sm rounded-md bg-white/10 px-2 text-neutral-100 placeholder:text-neutral-500",
		Placeholder:   "type to search…",
		Value:         p.search.Get,
		OnChange:      func(text string) { p.search.Set(text) },
		OnSubmit:      func(text string) { p.activateSelected(cx) },
		AutoFocus:     true,
		NoAutoCorrect: true,
	}
	headerChildren = append(headerChildren, searchInput)

	return core.View{
		Class:    "flex-row items-center px-2.5 py-1.5 gap-1.5",
		Style:    core.Style{Direction: core.Row, Padding: core.Symmetric(6, 10), Gap: 6, AlignItems: core.AlignCenter},
		Children: headerChildren,
	}
}

// buildList creates the scrollable history list.
func (p *PopupState) buildList(cx *core.Scope, filtered *core.Memo[[]history.Item]) core.Node {
	return base.List{
		Count: func() int {
			return len(filtered.Get())
		},
		Key: func(i int) any {
			items := filtered.Get()
			if i < len(items) {
				return items[i].ID
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			items := filtered.Get()
			idx := row.Index()
			if idx >= len(items) {
				return core.View{}
			}
			it := items[idx]
			return p.buildRow(cx, it, idx)
		},
		Selection:      p.selector,
		OnActivate:     func(i int) { p.activateSelected(cx) },
		EstimatedSize:  22,
		ItemStyle:      core.Style{Height: core.Pt(22)},
		ItemStyleFunc: func() core.Style {
			// Highlight selected row
			items := filtered.Get()
			if len(items) == 0 {
				return core.Style{}
			}
			cursor := p.selector.Cursor()
			for idx, it := range items {
				if it.ID == cursor {
					_ = idx
					return core.Style{
						Background:   core.RGBA(0x0a84ff, 0.8),
						CornerRadius: 4,
						Margin:       core.Symmetric(0, 4),
					}
				}
			}
			return core.Style{CornerRadius: 4, Margin: core.Symmetric(0, 4)}
		},
		ListStyle: core.Style{
			Padding: core.Symmetric(4, 0),
		},
		Empty: core.Text{
			Class:   "text-sm text-neutral-500 p-5 text-center",
			Content: "No history yet — copy something!",
			Style:   core.Style{Color: core.RGBA(0x808080, 1), FontSize: 13, Padding: core.All(20)},
		},
	}
}

// buildRow creates a single history item row.
func (p *PopupState) buildRow(cx *core.Scope, it history.Item, index int) core.Node {
	title := it.Preview
	if title == "" {
		switch it.Kind {
		case history.KindImage:
			title = fmt.Sprintf("Image %dx%d", it.ImageW, it.ImageH)
		case history.KindFile:
			title = it.FilePath
		}
	}

	badge := ""
	if index < 9 {
		badge = fmt.Sprintf("⌘%d", index+1)
	}

	rowChildren := []core.Node{
		core.Text{
			Class:    "flex-1 text-sm text-neutral-200 truncate",
			Content:  title,
			MaxLines: 1,
			Style:    core.Style{FontSize: 13, FlexGrow: 1, Color: core.RGBA(0xe5e5e5, 1)},
		},
	}

	if badge != "" {
		rowChildren = append(rowChildren, core.Text{
			Class:   "text-xs text-neutral-500",
			Content: badge,
			Style:   core.Style{FontSize: 11, Color: core.RGBA(0x808080, 1), Margin: core.Symmetric(0, 8)},
		})
	}

	return core.View{
		Class:    "flex-row items-center px-2.5 h-[22px] gap-1",
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(0, 10), Height: core.Pt(22), Gap: 4},
		Children: rowChildren,
	}
}

// buildFooter creates the bottom bar.
func (p *PopupState) buildFooter(cx *core.Scope) core.Node {
	if !p.s.ShowFooter {
		return core.View{}
	}

	return core.View{
		Class: "flex-row items-center px-2.5 py-1.5 gap-4 border-t border-white/10",
		Style: core.Style{
			Direction:   core.Row,
			Padding:     core.Symmetric(6, 10),
			Gap:         16,
			AlignItems:  core.AlignCenter,
			BorderWidth: 1,
			BorderColor: core.RGBA(0xffffff, 0.1),
			Borders:     core.Symmetric(1, 0),
		},
		Children: []core.Node{
			base.Button{
				Label: "Clear",
				OnPress: func(core.PressEvent) {
					p.store.Clear()
					p.Refresh()
				},
				Class: "text-xs text-red-400",
				Style: core.Style{FontSize: 12, Color: core.RGBA(0xe06060, 1)},
			},
			base.Button{
				Label: "Preferences…",
				OnPress: func(core.PressEvent) {
					// TODO: open settings window
				},
				Class: "text-xs text-neutral-400",
				Style: core.Style{FontSize: 12, Color: core.RGBA(0x999999, 1)},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			base.Button{
				Label: "Quit",
				OnPress: func(core.PressEvent) {
					desktop.RequestQuit(p.cx)
				},
				Class: "text-xs text-neutral-400",
				Style: core.Style{FontSize: 12, Color: core.RGBA(0x999999, 1)},
			},
		},
	}
}

// activateSelected copies the selected item's text to the clipboard and hides the popup.
func (p *PopupState) activateSelected(cx *core.Scope) {
	items := p.items.Get()
	// Find the selected item by cursor key
	cursorKey := p.selector.Cursor()
	for _, it := range items {
		if it.ID == cursorKey {
			// Copy text to clipboard
			if it.Text != "" {
				cx.SetClipboard(it.Text)
			}
			break
		}
	}
	// Also check by index if cursor is nil (fall back to first)
	if cursorKey == nil && len(items) > 0 {
		cx.SetClipboard(items[0].Text)
	}
	// Clear search and hide
	p.search.Set("")
	if p.panel != nil {
		p.panel.Hide()
	}
}

// filterItems returns items matching the query.
func filterItems(items []history.Item, query string, mode string) []history.Item {
	q := strings.ToLower(query)
	var result []history.Item
	for _, it := range items {
		text := strings.ToLower(it.Preview)
		switch mode {
		case "fuzzy":
			if fuzzyMatch(text, q) {
				result = append(result, it)
			}
		default:
			if strings.Contains(text, q) {
				result = append(result, it)
			}
		}
	}
	return result
}

// fuzzyMatch checks if all characters of query appear in order in text.
func fuzzyMatch(text, query string) bool {
	ti, qi := 0, 0
	for ti < len(text) && qi < len(query) {
		if text[ti] == query[qi] {
			qi++
		}
		ti++
	}
	return qi == len(query)
}
