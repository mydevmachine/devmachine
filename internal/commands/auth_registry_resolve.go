package commands

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/trust"
)

// resolveStep is one entry resolve signs on the kept branch.
type resolveStep struct {
	op       trust.Op
	device   *trust.Device
	recovery string
	// byRecovery is set when only the recovery key may sign it: removing
	// another principal, or rotating the recovery key.
	byRecovery bool
}

func newAuthRegistryResolveCmd(opts *options) *cobra.Command {
	var (
		keep string
		yes  bool
	)
	c := &cobra.Command{
		Use:   "resolve",
		Short: "Settle a fork whose two branches both revoke, by carrying one's revocations onto the other",
		Long: "When two hubs took different entries at the same position and both branches remove a " +
			"device or rotate the recovery key, the hubs cannot pick one by themselves. resolve keeps " +
			"one branch, this device's copy or the one --keep names, and signs on top of it every " +
			"revocation of the other branch it lacks, so nothing either side revoked is trusted again. " +
			"The hubs then take the kept branch at their next exchange; an entry only on the other " +
			"branch that adds a device is named by `devmachine auth list`, for its writer to sign again.\n\n" +
			"Removing another principal or rotating the recovery key needs the recovery key, read from " +
			"the terminal (or stdin) only when such a step is needed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRegistry(opts, cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if r == nil {
				return errNoRegistry
			}
			ctx := cmd.Context()
			logs := map[string][]trust.Entry{}
			for _, h := range r.hubs {
				a, err := fetchLog(ctx, h.Address, r.signer)
				if err != nil {
					cmd.PrintErrf("%s: %v\n", h.Name, err)
					continue
				}
				if a.Anchor == r.anchor {
					logs[h.Name] = a.Entries
				}
			}
			base := r.store.Log()
			if keep != "" {
				l, ok := logs[keep]
				if !ok {
					return fmt.Errorf("no hub named %s answered with this registry's log", keep)
				}
				base = l
			}
			if len(base) == 0 {
				return errors.New("this device holds no log: run `devmachine auth registry status` first")
			}
			var others [][]trust.Entry
			for _, h := range r.hubs {
				theirs, ok := logs[h.Name]
				if !ok {
					continue
				}
				if _, _, err := trust.Merge(r.anchor, base, theirs); errors.Is(err, trust.ErrFork) {
					others = append(others, theirs)
				}
			}
			if len(others) == 0 {
				cmd.Println("No hub's log forks from the kept one in a way the hubs cannot settle; nothing to sign.")
				return nil
			}
			end, err := trust.Replay(r.anchor, base)
			if err != nil {
				return err
			}
			steps, err := resolveSteps(r.anchor, base, end, others, ssh.FingerprintSHA256(r.signer.PublicKey()))
			if err != nil {
				return err
			}
			for _, s := range steps {
				if s.op != trust.OpRotateRecovery {
					continue
				}
				fp := s.recovery
				if pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.recovery)); err == nil {
					fp = ssh.FingerprintSHA256(pub)
				}
				if !yes {
					return fmt.Errorf("the other branch rotated the recovery key to %s, and keeping its revocations means rotating to it here too. "+
						"Only whoever holds that key's line can recover from then on: check it is yours, then run this again with --yes", fp)
				}
				cmd.Printf("Rotating the recovery key to the other branch's, %s.\n", fp)
			}
			var recovery ssh.Signer
			for _, s := range steps {
				if s.byRecovery && recovery == nil {
					line, err := readRecoveryLine(cmd)
					if err != nil {
						return err
					}
					if recovery, err = trust.ParseRecovery(line); err != nil {
						return err
					}
				}
			}
			holders := holdersOf(r.hubs, logs, base)
			if len(holders) == 0 {
				return errors.New("no hub holds the kept branch as it is: give --keep the hub that does")
			}
			// Every entry is signed and checked first, and the result must
			// settle every hub's log, before any of them is sent.
			planned := end
			log := append([]trust.Entry(nil), base...)
			var entries []trust.Entry
			for _, s := range steps {
				signer := r.signer
				if s.byRecovery {
					signer = recovery
				}
				e, err := planned.Write(s.op, s.device, s.recovery, signer, now())
				if err != nil {
					return fmt.Errorf("nothing was sent: signing %s: %w", describeStep(s), err)
				}
				if err := planned.Apply(e); err != nil {
					return fmt.Errorf("nothing was sent: %w", err)
				}
				log = append(log, e)
				entries = append(entries, e)
			}
			for name, theirs := range logs {
				if _, _, err := trust.Merge(r.anchor, log, theirs); err != nil {
					return fmt.Errorf("nothing was sent: the kept branch would still not settle %s: %w", name, err)
				}
			}
			for i, e := range entries {
				s := steps[i]
				taken := 0
				for _, h := range holders {
					if err := postEntry(ctx, h.Address, e); err != nil {
						cmd.PrintErrf("%s: %v\n", h.Name, err)
						continue
					}
					taken++
				}
				if taken == 0 {
					return fmt.Errorf("no hub took entry %d (%s); the entries before it were taken, and running resolve again carries on", e.Seq, describeStep(s))
				}
				cmd.Printf("Signed entry %d: %s.\n", e.Seq, describeStep(s))
			}
			if _, err := r.store.Adopt(log); err != nil {
				return fmt.Errorf("the hubs took the entries, but this device's copy did not: %w", err)
			}
			cmd.Println("The fork is settled: every other hub takes the kept branch at its next exchange, within a minute.")
			return nil
		},
	}
	c.Flags().StringVar(&keep, "keep", "", "keep the branch this hub holds instead of this device's copy")
	c.Flags().BoolVar(&yes, "yes", false, "rotate the recovery key to the other branch's when that is needed")
	return c
}

// resolveSteps lists what the kept branch base, ending in end, must sign so
// it carries every revocation of each other branch.
func resolveSteps(anchor string, base []trust.Entry, end trust.State, others [][]trust.Entry, self string) ([]resolveStep, error) {
	var steps []resolveStep
	removing := map[string]bool{}
	rotateTo := ""
	for _, other := range others {
		common := 0
		for common < len(base) && common < len(other) {
			a, _ := base[common].Hash()
			b, _ := other[common].Hash()
			if a != b {
				break
			}
			common++
		}
		removed, rotated, otherEnd, err := trust.Revocations(anchor, other, common)
		if err != nil {
			return nil, err
		}
		for _, d := range removed {
			t, ok := end.Find(d.Fingerprint)
			if !ok || removing[t.Name] {
				continue
			}
			removing[t.Name] = true
			steps = append(steps, resolveStep{op: trust.OpRemove, device: &trust.Device{Name: t.Name},
				byRecovery: t.Role == auth.Principal && t.Fingerprint != self})
		}
		if rotated && otherEnd.Recovery != end.Recovery {
			if rotateTo != "" && rotateTo != otherEnd.Recovery {
				return nil, errors.New("two other branches rotate the recovery key to different keys: settle one fork at a time with --keep")
			}
			rotateTo = otherEnd.Recovery
		}
	}
	if rotateTo != "" {
		steps = append(steps, resolveStep{op: trust.OpRotateRecovery, recovery: rotateTo, byRecovery: true})
	}
	// This device removing itself goes last: it signs nothing after.
	for i, s := range steps {
		if t, ok := end.Named(stepName(s)); ok && t.Fingerprint == self && s.op == trust.OpRemove {
			steps = append(append(steps[:i:i], steps[i+1:]...), s)
			break
		}
	}
	return steps, nil
}

func stepName(s resolveStep) string {
	if s.device == nil {
		return ""
	}
	return s.device.Name
}

// holdersOf are the hubs whose log is base exactly.
func holdersOf(hubs []hubEntry, logs map[string][]trust.Entry, base []trust.Entry) []hubEntry {
	var out []hubEntry
	for _, h := range hubs {
		l, ok := logs[h.Name]
		if !ok || len(l) != len(base) {
			continue
		}
		if same, _ := trust.Extends(base, l); same {
			out = append(out, h)
		}
	}
	return out
}

func describeStep(s resolveStep) string {
	if s.op == trust.OpRotateRecovery {
		return "rotate the recovery key to the one the other branch uses"
	}
	by := ""
	if s.byRecovery {
		by = ", with the recovery key"
	}
	return "remove " + s.device.Name + by
}
