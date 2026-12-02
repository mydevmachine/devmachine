package commands

import (
	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/widgets"
	"github.com/spf13/cobra"
)

type pageInfo struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

const homeSurface = "home"

func newWidgetsPagesCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "pages",
		Short: "List the pages of Home",
		Long: "Home can have more than one page. The first is <config>/boards/home.yml; " +
			"every other is a file in <config>/boards/home/, and its file name is its name. " +
			"`widgets add --page <name>` makes one; the app shows them as dots under Home.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _, err := config.Dir(opts.configDir)
			if err != nil {
				return err
			}
			names, err := widgets.Pages(dir, homeSurface)
			if err != nil {
				return err
			}
			pages := []pageInfo{{Name: homeSurface, Path: widgets.BoardPath(dir, homeSurface)}}
			for _, name := range names {
				pages = append(pages, pageInfo{Name: name, Path: widgets.PagePath(dir, homeSurface, name)})
			}
			if opts.format == formatJSON {
				return writeJSON(cmd.OutOrStdout(), pages)
			}
			for _, p := range pages {
				cmd.Printf("%s\t%s\n", p.Name, p.Path)
			}
			return nil
		},
	}
}
