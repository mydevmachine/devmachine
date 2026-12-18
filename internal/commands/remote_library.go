package commands

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/mydevmachine/devmachine/internal/apps"
	"github.com/mydevmachine/devmachine/internal/widgets"
)

// boardJSON is one board file as a client reads it: which surface and page
// it draws, what it holds, and what is wrong with it.
type boardJSON struct {
	Surface  string            `json:"surface"`
	Page     string            `json:"page,omitempty"`
	Board    widgets.Board     `json:"board"`
	Problems []widgets.Problem `json:"problems"`
}

func (b serveBackend) Config(context.Context) (any, error) {
	cfg, dir, err := b.config()
	if err != nil {
		return nil, err
	}
	return asJSON(dir, cfg), nil
}

// Boards answers every board the configuration holds, each surface's own
// and each of its pages. A surface with no file yet is left out, as the app
// draws its defaults for it.
func (b serveBackend) Boards(context.Context) (any, error) {
	_, dir, err := b.config()
	if err != nil {
		return nil, err
	}
	out := []boardJSON{}
	add := func(surface, page, path string) error {
		board, _, problems, err := widgets.ReadBoard(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if problems == nil {
			problems = []widgets.Problem{}
		}
		out = append(out, boardJSON{Surface: surface, Page: page, Board: board, Problems: problems})
		return nil
	}
	for _, surface := range boardSurfaces() {
		if err := add(surface, "", widgets.BoardPath(dir, surface)); err != nil {
			return nil, err
		}
		pages, err := widgets.Pages(dir, surface)
		if err != nil {
			return nil, err
		}
		for _, page := range pages {
			if err := add(surface, page, filepath.Join(widgets.PagesDir(dir, surface), page+".yml")); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (b serveBackend) Widgets(ctx context.Context) (any, error) {
	catalog, _, err := loadCatalog(ctx, b.opts)
	return catalog, err
}

func (b serveBackend) Apps(ctx context.Context) (any, error) {
	catalog, _, err := loadApps(ctx, b.opts)
	return catalog, err
}

func (serveBackend) WidgetContract() any { return widgets.CurrentContract() }

func (serveBackend) AppContract() any { return apps.CurrentContract() }

// boardSurfaces are the surfaces the contract knows, in a stable order.
func boardSurfaces() []string {
	names := make([]string, 0, len(widgets.CurrentContract().Surfaces))
	for name := range widgets.CurrentContract().Surfaces {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
