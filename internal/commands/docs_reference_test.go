package commands

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Every command and flag a person can see is in its section of the command
// reference, which the use-devmachine skill carries a copy of. It looks for
// the name anywhere in the section of the top-level command, so a flag two
// subcommands share counts for both.
func TestCommandReferenceNamesEveryCommandAndFlag(t *testing.T) {
	page, err := os.ReadFile("../../docs/reference/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	sections := map[string]string{}
	for _, part := range strings.Split("\n"+string(page), "\n## ")[1:] {
		heading, body, _ := strings.Cut(part, "\n")
		for _, name := range strings.Split(heading, ",") {
			top := strings.Fields(name)[0]
			sections[top] += body
		}
	}
	has := func(section, word string) bool {
		return regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(word) + `([^\w-]|$)`).MatchString(section)
	}
	var walk func(c *cobra.Command, top string)
	walk = func(c *cobra.Command, top string) {
		if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
			return
		}
		section, ok := sections[top]
		if !ok {
			t.Errorf("docs/reference/commands.md has no section for %q", top)
			return
		}
		if c.Name() != top && !has(section, c.Name()) {
			t.Errorf("docs/reference/commands.md, section %s: %q is missing", top, c.CommandPath())
		}
		c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
			if !f.Hidden && f.Name != "help" && !has(section, "--"+f.Name) {
				t.Errorf("docs/reference/commands.md, section %s: `%s --%s` is missing", top, c.CommandPath(), f.Name)
			}
		})
		for _, sub := range c.Commands() {
			walk(sub, top)
		}
	}
	for _, c := range NewRootCmd().Commands() {
		walk(c, c.Name())
	}
}
