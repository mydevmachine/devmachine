package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// The levels of access devmachine has on a machine.
//
// AccessAdministrator is what every machine had before levels existed, and
// what a machine with no `access:` still has. AccessAccount is a machine
// where devmachine holds one OS account and nothing more: it runs sessions,
// commands and apps inside that account, and never touches the system.
const (
	AccessAdministrator = "administrator"
	AccessAccount       = "account"
)

// AccountOnly says devmachine may not administer this machine.
//
// A level this CLI does not know, written by a newer one, counts as account
// only: refusing an administrator's job on a machine that allows it costs a
// message, while attempting one on a machine that does not allow it costs a
// half-done change.
func (m Machine) AccountOnly() bool {
	return m.Access != "" && m.Access != AccessAdministrator
}

// AccessLabel is how a person reads the machine's level.
func (m Machine) AccessLabel() string {
	if m.AccountOnly() {
		return "this account only"
	}
	return "administrator"
}

// SetMachineAccess writes a machine's level and the login that goes with it,
// leaving every other field and every comment as it was. Administrator
// removes `access:`, since that is what a machine without it already has.
func SetMachineAccess(dir, name, access, user string) error {
	if access != AccessAdministrator && access != AccessAccount {
		return fmt.Errorf("access is %q or %q, not %q", AccessAdministrator, AccessAccount, access)
	}
	if user == "" {
		return fmt.Errorf("machine %q needs the login that goes with its access", name)
	}
	value := access
	if access == AccessAdministrator {
		value = ""
	}
	return locked(dir, func() error {
		return editDocument(dir, func(root *yaml.Node) error {
			machines := field(root, "machines")
			if machines != nil && machines.Kind == yaml.SequenceNode {
				for _, entry := range machines.Content {
					if entry.Kind == yaml.MappingNode && scalar(field(entry, "name")) == name {
						setField(entry, "access", stringNode(value))
						setField(entry, "user", stringNode(user))
						return nil
					}
				}
			}
			return fmt.Errorf("`machines` has no entry named %q", name)
		})
	})
}
