package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mydevmachine/devmachine/internal/config"
	"github.com/mydevmachine/devmachine/internal/doctor"
	"github.com/mydevmachine/devmachine/internal/packages"
	"github.com/mydevmachine/devmachine/internal/serve"
)

var errHubTooOldForSettings = errors.New("is too old to hold package settings in the private layer: update it with `devmachine update`")

// privateSettingKeys lists, as <package>.<name>, the settings among these
// whose package says they are private: an address or a login typed into a
// setting. It reads the packages already on this computer.
func privateSettingKeys(dir, release string, all ...map[string]any) []string {
	keys, _ := keysIn(packages.OpenCached(dir, release), all...)
	return keys
}

// privateSettingKeysOrUnknown is privateSettingKeys, and the packages it
// could not read, whose settings it cannot tell about.
// A release pinned a moment ago is not on this computer yet: it is fetched
// then, rather than the edit refused.
func privateSettingKeysOrUnknown(ctx context.Context, dir, release string, all ...map[string]any) (keys, unknown []string) {
	keys, unknown = keysIn(packages.OpenCached(dir, release), all...)
	if len(unknown) == 0 {
		return keys, nil
	}
	if store, err := openStore(ctx, dir, release); err == nil {
		return keysIn(store, all...)
	}
	return keys, unknown
}

func keysIn(store *packages.Store, all ...map[string]any) (keys, unknown []string) {
	for _, settings := range all {
		for key := range settings {
			pkg, name, ok := strings.Cut(key, ".")
			if !ok || slices.Contains(keys, key) {
				continue
			}
			found, err := store.Get(pkg)
			if err != nil {
				if !slices.Contains(unknown, pkg) {
					unknown = append(unknown, pkg)
				}
				continue
			}
			if found.Manifest.Variables[name].Private {
				keys = append(keys, key)
			}
		}
	}
	slices.Sort(keys)
	slices.Sort(unknown)
	return keys, unknown
}

// everySetting is the settings of every machine and workspace.
func everySetting(cfg config.Config) []map[string]any {
	var out []map[string]any
	for _, m := range cfg.Machines {
		out = append(out, m.Settings)
	}
	for _, w := range cfg.Workspaces {
		out = append(out, w.Settings)
	}
	return out
}

// newPrivateSettings is the private settings among keys that the private
// layer does not hold yet.
func newPrivateSettings(dir string, keys []string) ([]string, error) {
	held, err := config.PrivateSettings(dir)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return slices.Contains(held, k) }), nil
}

// keepSettingsPrivate runs before an edit writes settings to a split
// configuration: a setting its package calls private goes to the private
// layer, so it never reaches config.yml and the repository.
func keepSettingsPrivate(ctx context.Context, dir, release string, settings map[string]any) error {
	if !config.IsSplit(dir) || len(settings) == 0 {
		return nil
	}
	found, unknown := privateSettingKeysOrUnknown(ctx, dir, release, settings)
	if len(unknown) > 0 {
		// Without the package, a private setting would go to config.yml
		// and the repository unnoticed.
		return fmt.Errorf("cannot tell whether the settings of %s are private: the package is not on this computer. "+
			"Run `devmachine packages pin` or `devmachine sync --check`, then this again", strings.Join(unknown, ", "))
	}
	keys, err := newPrivateSettings(dir, found)
	if err != nil || len(keys) == 0 {
		return err
	}
	if err := hubsHoldPrivateSettings(ctx, dir); err != nil {
		return fmt.Errorf("%s would reach config.yml and the repository: %w", strings.Join(keys, ", "), err)
	}
	return config.AddPrivateSettings(dir, keys...)
}

// CheckPrivateSettings is the doctor check that names a setting a split
// configuration keeps in config.yml although its package calls it private.
const CheckPrivateSettings = "private settings"

// privateSettingsCheck warns about such settings on a machine and its
// workspaces, as when a package starts calling a setting private after the
// split.
func privateSettingsCheck(opts *options, dir string) (doctor.Check, bool) {
	if !config.IsSplit(dir) {
		return doctor.Check{}, false
	}
	cfg, err := loadConfig(opts)
	if err != nil {
		return doctor.Check{}, false
	}
	m, ok := doctorMachine(cfg, opts.machine)
	if !ok {
		return doctor.Check{}, false
	}
	all := []map[string]any{m.Settings}
	for _, w := range cfg.WorkspacesOn(m.Name) {
		all = append(all, w.Settings)
	}
	keys, err := newPrivateSettings(dir, privateSettingKeys(dir, cfg.Packages, all...))
	if err != nil || len(keys) == 0 {
		return doctor.Check{}, false
	}
	return doctor.Check{Name: CheckPrivateSettings, Status: doctor.StatusWarn,
		Detail: strings.Join(keys, ", ") + " stay in config.yml and the repository, and their packages call them private: " +
			"run `devmachine config split --yes`"}, true
}

var errHubTooOldForHubs = errors.New("is too old to find the other hubs in the private layer: update it with `devmachine update`")

// hubsHoldCapability refuses while a hub is down or does not list capability.
func hubsHoldCapability(ctx context.Context, hubs []hubEntry, capability string, tooOld error) error {
	var errs []error
	for _, h := range hubs {
		caps, err := hubCapabilities(ctx, h.Address)
		if err == nil && !slices.Contains(caps, capability) {
			err = tooOld
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("every hub must be up and new enough:\n%w", errors.Join(errs...))
	}
	return nil
}

// hubsHoldPrivateSettings refuses while a hub cannot read a private layer
// that holds settings: it would keep running on the configuration it had.
func hubsHoldPrivateSettings(ctx context.Context, dir string) error {
	f, err := readHubs(dir)
	if err != nil || len(f.Hubs) == 0 {
		return err
	}
	var errs []error
	for _, h := range f.Hubs {
		caps, err := hubCapabilities(ctx, h.Address)
		if err == nil && !slices.Contains(caps, serve.CapPrivateSettings) {
			err = errHubTooOldForSettings
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("every hub must be up and able to hold package settings:\n%w", errors.Join(errs...))
	}
	return nil
}
