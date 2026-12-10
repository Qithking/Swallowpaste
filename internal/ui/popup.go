// Package ui builds the clipboard history popup: a transparent panel with a
// search field, a scrollable history list, and a footer.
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
	cx    *core.Scope
	store *history.Store
	s     settings.Settings

	// Signals (NewSignalFunc for slices which are not comparable)
	items  *core.Signal[[]history.Item]
	search *core.Signal[string]
	selected *core.Signal[int]
}

// NewPopupPanel creates and opens (hidden) the popup panel.
func NewPopupPanel(cx *core.Scope, store *history.Store, s settings.Settings) *core.Window {
	state := &PopupState{
		cx:    cx,
		store: store,
		s:     s,
	}
	state.items = core.NewSignalFunc(cx, store.List(s.MaxItems), nil)
	state.search = core.NewSignal(cx, "")
	state.selected = core.NewSignal(cx, 0)

	content := func(cx *core.Scope) core.Node {
		return state.buildContent(cx)
	}

	panel := desktop.OpenPanel(cx, desktop.PanelOptions{
		Width:       core.Points(s.PopupWidth),
		Height:      core.Points(s.PopupHeight),
		FitContent:  false,
		Transparent: true,
		HideOnBlur:  true,
	}, content)

	panel.Hide()
	return panel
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
		Style: core.Style{
			Direction:    core.Column,
			FlexGrow:     1,
			Background:   core.RGBA(0x1c1c1e, 0.85),
			CornerRadius: 12,
			Overflow:     core.Hidden,
			PaddingEnv:   core.EnvAll(core.EnvSafeArea),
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
			Content: "Swallowpaste",
			Style: core.Style{
				FontSize:   13,
				FontWeight: core.FontWeightSemibold,
				Color:      core.RGBA(0x999999, 1),
				Margin:     core.Symmetric(0, 8),
				AlignSelf:  core.AlignCenter,
			},
		})
	}

	searchInput := core.Input{
		Placeholder:   "type to search…",
		Value:         p.search.Get,
		OnChange:      func(text string) { p.search.Set(text) },
		OnSubmit:      func(text string) { p.activateSelected(cx) },
		AutoFocus:     true,
		NoAutoCorrect: true,
		Style: core.Style{
			FlexGrow:     1,
			Height:       core.Pt(23),
			FontSize:     13,
			CornerRadius: 6,
			Padding:      core.Symmetric(0, 8),
			Background:   core.RGBA(0xffffff, 0.08),
		},
	}
	headerChildren = append(headerChildren, searchInput)

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			Padding:    core.Symmetric(6, 10),
			Gap:        6,
			AlignItems: core.AlignCenter,
		},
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
		OnActivate: func(i int) {
			p.selected.Set(i)
			p.activateSelected(cx)
		},
		EstimatedSize: 22,
		Empty: core.Text{
			Content: "No history yet",
			Style: core.Style{
				Color:    core.RGBA(0x808080, 1),
				FontSize: 13,
				Padding:  core.All(20),
			},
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
			Content: title,
			MaxLines: 1,
			Style: core.Style{
				FontSize: 13,
				FlexGrow: 1,
				Color:    core.RGBA(0xe5e5e5, 1),
			},
		},
	}

	if badge != "" {
		rowChildren = append(rowChildren, core.Text{
			Content: badge,
			Style: core.Style{
				FontSize: 11,
				Color:    core.RGBA(0x808080, 1),
				Margin:   core.Symmetric(0, 8),
			},
		})
	}

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Padding:    core.Symmetric(0, 10),
			Height:     core.Pt(22),
			Gap:        4,
		},
		Children: rowChildren,
	}
}

// buildFooter creates the bottom bar.
func (p *PopupState) buildFooter(cx *core.Scope) core.Node {
	if !p.s.ShowFooter {
		return core.View{}
	}

	return core.View{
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
					p.refresh()
				},
				Style: core.Style{
					FontSize: 12,
					Color:    core.RGBA(0xe06060, 1),
				},
			},
			base.Button{
				Label: "Preferences…",
				OnPress: func(core.PressEvent) {
					// TODO: open settings window
				},
				Style: core.Style{
					FontSize: 12,
					Color:    core.RGBA(0x999999, 1),
				},
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			base.Button{
				Label: "Quit",
				OnPress: func(core.PressEvent) {
					desktop.RequestQuit(p.cx)
				},
				Style: core.Style{
					FontSize: 12,
					Color:    core.RGBA(0x999999, 1),
				},
			},
		},
	}
}

// activateSelected copies the selected item to the clipboard and hides the popup.
func (p *PopupState) activateSelected(cx *core.Scope) {
	// TODO: implement copy/paste logic with modifier key matrix
}

// refresh reloads items from the store.
func (p *PopupState) refresh() {
	p.items.Set(p.store.List(p.s.MaxItems))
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
