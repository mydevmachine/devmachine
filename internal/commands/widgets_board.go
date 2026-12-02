package commands

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/widgets"
	"github.com/spf13/cobra"
)

type boardChange struct {
	Board    string            `json:"board"`
	Page     string            `json:"page,omitempty"`
	Path     string            `json:"path"`
	Widget   *widgets.Instance `json:"widget,omitempty"`
	Removed  string            `json:"removed,omitempty"`
	Moved    string            `json:"moved,omitempty"`
	Order    []string          `json:"order,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
}

func newWidgetsAddCmd(opts *options) *cobra.Command {
	var board, page, id, size, at, after, before string
	var sets []string
	c := &cobra.Command{
		Use:   "add <package/widget>",
		Short: "Place a widget on a board",
		Long: "On Home, without --at it takes the first free spot, scanning rows of 8pt " +
			"from the top left. In a sidebar, the menu bar or its popover it goes at the " +
			"end of the list, or next to --after or --before. The board is re-read first " +
			"and written atomically; a board with a problem is refused, never rewritten.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkAnchors(cmd); err != nil {
				return err
			}
			catalog, dir, err := loadCatalog(cmd.Context(), opts)
			if err != nil {
				return err
			}
			entry, ok := catalog.Find(args[0])
			if !ok {
				return fmt.Errorf("no widget named %q: `devmachine widgets list` shows every widget there is", args[0])
			}
			if !entry.Available {
				return fmt.Errorf("%s is not available yet: %s", entry.Name, entry.UnavailableReason)
			}
			if err := checkBoardSurface(board); err != nil {
				return err
			}
			path, err := boardFile(dir, board, page)
			if err != nil {
				return err
			}
			contract := widgets.CurrentContract()
			layout := contract.Surfaces[board].Layout
			ordered := widgets.IsOrdered(board)
			switch {
			case ordered && at != "":
				return fmt.Errorf("--at places a widget on Home's canvas; in the %s area use --after or --before", board)
			case !ordered && (after != "" || before != ""):
				return fmt.Errorf("--after and --before order a sidebar's list; the %s area is a canvas, so use --at", board)
			case layout == widgets.LayoutSlot && size != "":
				return errors.New("a widget in the menu bar has no size: it is one line of text, so it takes no --size")
			case layout == widgets.LayoutTabs && size != "":
				return errors.New("a tab fills the menu bar popover, so it takes no --size")
			case layout == widgets.LayoutSlot && slices.Contains(entry.Fits, layout) && !widgets.DrawnIn(entry.View.Kind, layout):
				return fmt.Errorf("%s does not fit the %s area: %s", entry.Name, board, widgets.MenubarViewProblem(entry.View.Kind))
			case !slices.Contains(entry.Surfaces, board):
				return fmt.Errorf("%s does not fit the %s area: it fits %s", entry.Name, board, strings.Join(entry.Surfaces, ", "))
			}

			b, read, err := readValidBoard(path, board, page, catalog.Find)
			if err != nil {
				return err
			}
			if layout == widgets.LayoutSlot && len(b.Widgets) >= contract.SlotMax {
				return fmt.Errorf("the menubar holds %d widgets: take one off first with `devmachine widgets remove <id> --board menubar`", contract.SlotMax)
			}
			if other, taken := b.IDOfType(entry.Name); entry.Single && taken {
				return fmt.Errorf("%s goes on a board once, and the %s board has it as %s", entry.Name, board, other)
			}

			if layout == widgets.LayoutStack || !ordered {
				size, err = entrySize(entry, size)
			}
			if err != nil {
				return err
			}
			with, err := inputValues(entry, sets)
			if err != nil {
				return err
			}
			switch {
			case id == "":
				id = widgets.NextID(b, entry.Widget)
			case !widgets.ValidInstanceID(id):
				return fmt.Errorf("id %q: use lower case letters, digits and dashes", id)
			case b.HasID(id):
				return fmt.Errorf("id %q is already on the %s board", id, board)
			}
			cfg, err := loadConfigOrEmpty(dir)
			if err != nil {
				return err
			}
			warnings := widgets.OptionWarnings(id, entry, with, targetNamesOf(cfg))

			instance := widgets.Instance{ID: id, Type: entry.Name, With: with, Size: size}
			where := "at the end"
			if ordered {
				if err := b.Insert(instance, after, before); err != nil {
					return err
				}
				switch {
				case after != "":
					where = "after " + after
				case before != "":
					where = "before " + before
				}
			} else {
				w, h, _ := widgets.FrameFor(sizeToFrame(entry, size))
				instance.Frame = widgets.Frame{W: w, H: h}
				if at == "" {
					instance.Frame = widgets.FreeSpot(widgets.EstimateHeights(b, catalog.Find), w, h)
				} else if instance.Frame.X, instance.Frame.Y, err = parsePoint(at); err != nil {
					return err
				}
				if size == widgets.SizeAuto {
					instance.Frame.H = 0
				}
				instance.Z = widgets.NextZ(b)
				b.Widgets = append(b.Widgets, instance)
				where = fmt.Sprintf("at %d,%d", instance.Frame.X, instance.Frame.Y)
			}
			if err := widgets.WriteBoard(path, read, b); err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), boardChange{Board: board, Page: page, Path: path, Widget: &instance, Warnings: warnings})
			}
			cmd.Printf("added %s (%s) to the %s board %s\n", id, entry.Name, boardName(board, page), where)
			printWarnings(cmd, warnings)
			return nil
		},
	}
	c.Flags().StringVar(&board, "board", "home", "the board to place it on: home, sidebar, context-sidebar, menubar or menubar-panel")
	c.Flags().StringVar(&page, "page", "", pageFlagHelp+"; a page that does not exist yet is made, empty")
	c.Flags().StringVar(&id, "id", "", "the instance id (default: the widget's name, made unique)")
	c.Flags().StringArrayVar(&sets, "set", nil, "an input value, as name=value, or name=a,b for a choice of many (repeatable)")
	c.Flags().StringVar(&size, "size", "", "a preset the widget takes, or auto for a view that grows (default: auto when its view grows, else its default_size); none in the menu bar")
	c.Flags().StringVar(&at, "at", "", "on Home, the top-left corner in points, as x,y (default: the first free spot)")
	c.Flags().StringVar(&after, "after", "", "in a sidebar or the menu bar, the id it goes right after")
	c.Flags().StringVar(&before, "before", "", "in a sidebar or the menu bar, the id it goes right before")
	c.MarkFlagsMutuallyExclusive("after", "before")
	return c
}

// presetSize is the preset a widget gets: --size, or its default_size.
func presetSize(entry widgets.Entry, size string) (string, error) {
	if size == "" {
		size = entry.DefaultSize
	}
	if !slices.Contains(entry.Sizes, size) {
		return "", fmt.Errorf("%s does not come in size %q: it takes %s", entry.Name, size, strings.Join(entry.Sizes, ", "))
	}
	return size, nil
}

// sizeToFrame is the preset whose width a widget starts at: its own, or the
// default_size of one that follows its content.
func sizeToFrame(entry widgets.Entry, size string) string {
	if size == widgets.SizeAuto {
		return entry.DefaultSize
	}
	return size
}

// entrySize is the size a widget in a sidebar or on Home gets: --size, else
// auto when its view grows with its content, else its default_size.
func entrySize(entry widgets.Entry, size string) (string, error) {
	grows := widgets.Grows(entry.View.Kind)
	switch {
	case size == "" && grows:
		return widgets.SizeAuto, nil
	case size == widgets.SizeAuto && grows:
		return size, nil
	case size == widgets.SizeAuto:
		return "", fmt.Errorf("%s does not grow with its content, so it takes no --size auto: it takes %s", entry.Name, strings.Join(entry.Sizes, ", "))
	}
	return presetSize(entry, size)
}

func newWidgetsRemoveCmd(opts *options) *cobra.Command {
	var board, page string
	c := &cobra.Command{
		Use:   "remove <id>",
		Short: "Take a widget off a board",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			if err := checkBoardSurface(board); err != nil {
				return err
			}
			catalog, err := cachedCatalog(dir)
			if err != nil {
				return err
			}
			path, err := boardFile(dir, board, page)
			if err != nil {
				return err
			}
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) && !widgets.IsOrdered(board) {
				return fmt.Errorf("there is no %s board at %s", boardName(board, page), path)
			}
			b, read, err := readValidBoard(path, board, page, catalog.Find)
			if err != nil {
				return err
			}
			if err := b.Remove(args[0]); err != nil {
				return err
			}
			if err := widgets.WriteBoard(path, read, b); err != nil {
				return err
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), boardChange{Board: board, Page: page, Path: path, Removed: args[0]})
			}
			cmd.Printf("removed %s from the %s board\n", args[0], boardName(board, page))
			return nil
		},
	}
	c.Flags().StringVar(&board, "board", "home", "the board to take it off")
	c.Flags().StringVar(&page, "page", "", pageFlagHelp)
	return c
}

func newWidgetsMoveCmd(opts *options) *cobra.Command {
	var board, after, before string
	c := &cobra.Command{
		Use:   "move <id>",
		Short: "Move a widget along a list: a sidebar, the menu bar or its popover",
		Long: "Puts the widget right after --after or right before --before. Home has no " +
			"order; a missing board is read as the area's default board. The board is " +
			"re-read first and written atomically.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkAnchors(cmd); err != nil {
				return err
			}
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			if err := checkBoardSurface(board); err != nil {
				return err
			}
			if !widgets.IsOrdered(board) {
				return fmt.Errorf("the %s area is a canvas: a widget there has a place, not a turn in a list; move it in the app or change its frame", board)
			}
			catalog, err := cachedCatalog(dir)
			if err != nil {
				return err
			}
			path := widgets.BoardPath(dir, board)
			b, read, err := readValidBoard(path, board, "", catalog.Find)
			if err != nil {
				return err
			}
			orderBefore := boardOrder(b)
			if err := b.Move(args[0], after, before); err != nil {
				return err
			}
			if !slices.Equal(orderBefore, boardOrder(b)) {
				if err := widgets.WriteBoard(path, read, b); err != nil {
					return err
				}
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), boardChange{Board: board, Path: path, Moved: args[0], Order: boardOrder(b)})
			}
			if after != "" {
				cmd.Printf("moved %s after %s on the %s board\n", args[0], after, board)
			} else {
				cmd.Printf("moved %s before %s on the %s board\n", args[0], before, board)
			}
			return nil
		},
	}
	c.Flags().StringVar(&board, "board", "", "the board: sidebar, context-sidebar, menubar or menubar-panel")
	c.Flags().StringVar(&after, "after", "", "the id it goes right after")
	c.Flags().StringVar(&before, "before", "", "the id it goes right before")
	c.MarkFlagsMutuallyExclusive("after", "before")
	c.MarkFlagsOneRequired("after", "before")
	_ = c.MarkFlagRequired("board")
	return c
}

func boardOrder(b widgets.Board) []string {
	order := make([]string, len(b.Widgets))
	for i, w := range b.Widgets {
		order[i] = w.ID
	}
	return order
}

// checkAnchors refuses --after or --before given with an empty id, which the
// empty default would otherwise read as not given.
func checkAnchors(cmd *cobra.Command) error {
	for _, name := range []string{"after", "before"} {
		if v, _ := cmd.Flags().GetString(name); cmd.Flags().Changed(name) && v == "" {
			return fmt.Errorf("--%s needs an id", name)
		}
	}
	return nil
}

func checkBoardSurface(board string) error {
	surface, ok := widgets.CurrentContract().Surfaces[board]
	switch {
	case !ok:
		return fmt.Errorf("there is no %s area: the areas are %s", board, strings.Join(widgets.SurfaceNames(), ", "))
	case surface.Status == widgets.StatusPlanned:
		return fmt.Errorf("the %s area arrives in a later version", board)
	}
	return nil
}

const pageFlagHelp = "a page of Home other than the first: <config>/boards/home/<page>.yml"

// boardFile is the file a command edits: the area's board, or one page of it.
// Only a canvas has pages, and a page's name is written like an id.
func boardFile(dir, board, page string) (string, error) {
	switch {
	case page == "":
		return widgets.BoardPath(dir, board), nil
	case widgets.IsOrdered(board):
		return "", fmt.Errorf("--page is for Home: the %s area has one board", board)
	case page == board:
		return "", fmt.Errorf("the first page of %s is its own board: leave --page out", board)
	}
	path := widgets.PagePath(dir, board, page)
	if _, err := os.Stat(path); err == nil || widgets.ValidPageName(board, page) {
		return path, nil
	}
	return "", fmt.Errorf("page %q: use lower case letters, digits and dashes, at most %d", page, widgets.MaxPageName)
}

func boardName(board, page string) string {
	if page == "" {
		return board
	}
	return board + "/" + page
}

// readValidBoard reads the board, or starts the area's default board when there is none.
// A board with a problem is refused: rewriting it would turn somebody's typo
// into lost widgets.
func readValidBoard(path, surface, page string, lookup widgets.Lookup) (widgets.Board, []byte, error) {
	b, read, problems, err := boardProblems(path, lookup)
	if errors.Is(err, os.ErrNotExist) {
		if page != "" {
			return widgets.NewBoard(surface), nil, nil
		}
		return widgets.DefaultBoard(surface), nil, nil
	}
	if err != nil {
		return widgets.Board{}, nil, err
	}
	if len(problems) > 0 {
		lines := make([]string, len(problems))
		for i, p := range problems {
			lines[i] = p.Error()
		}
		return widgets.Board{}, nil, fmt.Errorf("the board has a problem, so it was not changed:\n%s", strings.Join(lines, "\n"))
	}
	return b, read, nil
}

func inputValues(entry widgets.Entry, sets []string) (map[string]any, error) {
	with := map[string]any{}
	for _, set := range sets {
		name, raw, ok := strings.Cut(set, "=")
		if !ok {
			return nil, fmt.Errorf("--set %q: write it as name=value", set)
		}
		input, known := entry.Inputs[name]
		if !known {
			return nil, fmt.Errorf("%s has no input %q: it takes %s", entry.Name, name, orNoInputs(sortedNames(entry.Inputs)))
		}
		value, err := widgets.CoerceInput(name, input, raw)
		if err != nil {
			return nil, err
		}
		with[name] = value
	}
	return with, nil
}

func orNoInputs(names []string) string {
	if len(names) == 0 {
		return "no input"
	}
	return strings.Join(names, ", ")
}

func parsePoint(s string) (int, int, error) {
	xs, ys, ok := strings.Cut(s, ",")
	x, errX := strconv.Atoi(strings.TrimSpace(xs))
	y, errY := strconv.Atoi(strings.TrimSpace(ys))
	if !ok || errX != nil || errY != nil || x < 0 || y < 0 {
		return 0, 0, fmt.Errorf("--at %q: write it as x,y in points, both 0 or more", s)
	}
	return widgets.Snap(x), widgets.Snap(y), nil
}

// printWarnings writes each warning to stderr, so stdout keeps only what
// the command did.
func printWarnings(cmd *cobra.Command, warnings []string) {
	for _, w := range warnings {
		cmd.PrintErrf("warning: %s\n", w)
	}
}
