package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/doctor"
	"github.com/mydevmachine/devmachine/internal/repo"
	"github.com/mydevmachine/devmachine/internal/sentinel"
)

// CheckConfigWrite is the doctor check that names a workspace able to push
// to the configuration's repository. auth.yml lives there, and every hub
// trusts what it says within a minute, so such a workspace can make any key
// a principal of the network.
const CheckConfigWrite = "configuration write"

// configPushScript asks, as one workspace's account, whether it can push to
// GitHub repository $1: through its gh login, and through an SSH key GitHub
// accepts. It only asks; nothing is pushed and no known_hosts is written.
const configPushScript = `r=$1
PATH="$HOME/.local/bin:$PATH"
if command -v gh >/dev/null 2>&1 && [ "$(gh api "repos/$r" --jq .permissions.push 2>/dev/null)" = true ]; then
  echo gh
fi
if command -v ssh >/dev/null 2>&1 && ssh -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=no \
  -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR git@github.com "git-receive-pack '$r.git'" </dev/null 2>/dev/null \
  | head -c 400 | grep -q 'refs/'; then
  echo ssh
fi
`

// configWriteCheck runs configPushScript for every workspace on a machine
// doctor reached. It is a warning, never a failure: today's mitigation is a
// change in how the workspace logs in, not something the machine lacks.
func configWriteCheck(ctx context.Context, opts *options, dir string, checks []doctor.Check) (doctor.Check, bool) {
	remoteURL, err := repo.HasRemote(ctx, dir)
	if err != nil || remoteURL == "" {
		return doctor.Check{}, false
	}
	match := githubRepo.FindStringSubmatch(remoteURL)
	if match == nil {
		return doctor.Check{}, false
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		return doctor.Check{}, false
	}
	m, ok := doctorMachine(cfg, opts.machine)
	if !ok || m.Self || !reachable(m, checks) {
		return doctor.Check{}, false
	}
	workspaces := cfg.WorkspacesOn(m.Name)
	if len(workspaces) == 0 {
		return doctor.Check{}, false
	}
	raw, _, err := dial(ctx, m, "")
	if err != nil {
		return doctor.Check{}, false
	}
	defer raw.Close()
	root := elevate(raw)
	var can, unchecked []string
	for _, w := range workspaces {
		out, err := sentinel.AsUser(root, w.LinuxUser(), "root").Run(ctx,
			"sh -c "+sentinelQuote(configPushScript)+" sh "+sentinelQuote(match[1]))
		if err != nil {
			unchecked = append(unchecked, w.Name)
			continue
		}
		var ways []string
		for _, line := range strings.Split(out, "\n") {
			if way := strings.TrimSpace(line); way == "gh" || way == "ssh" {
				ways = append(ways, way)
			}
		}
		if len(ways) > 0 {
			can = append(can, fmt.Sprintf("%s (%s)", w.Name, strings.Join(ways, ", ")))
		}
	}
	if len(can) == 0 && len(unchecked) == 0 {
		return doctor.Check{Name: CheckConfigWrite, Status: doctor.StatusPass,
			Detail: "no workspace can push to " + match[1]}, true
	}
	var parts []string
	if len(can) > 0 {
		parts = append(parts, fmt.Sprintf(
			"%s can push to %s, where auth.yml decides who the hubs trust: give the workspace a login limited to its own repositories",
			strings.Join(can, ", "), match[1]))
	}
	if len(unchecked) > 0 {
		parts = append(parts, "could not ask as "+strings.Join(unchecked, ", ")+" whether it can push to "+match[1])
	}
	return doctor.Check{Name: CheckConfigWrite, Status: doctor.StatusWarn, Detail: strings.Join(parts, "; ") +
		"; see https://mydevmachine.sh/how-it-works/devices-and-auth/#who-can-write-to-the-repository"}, true
}

// doctorMachine is the machine doctor checks: the one named, or the only one.
func doctorMachine(cfg config.Config, name string) (config.Machine, bool) {
	if name != "" {
		m, err := cfg.Machine(name)
		return m, err == nil
	}
	if len(cfg.Machines) == 1 {
		return cfg.Machines[0], true
	}
	return config.Machine{}, false
}
