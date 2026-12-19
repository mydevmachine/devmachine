// Package gitwatch notices when a repository a session works in moves: its
// HEAD, its index or its refs. It finds the repositories from the working
// directories of the processes inside tmux, and compares a few file times
// each pass, so watching costs a handful of stat calls.
package gitwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mydevmachine/devmachine/internal/remote"
)

// What moved in a repository.
const (
	Head  = "head"
	Index = "index"
	Refs  = "refs"
)

// Repo is a repository a session works in, and the account that works in it.
type Repo struct {
	Path  string
	Owner string
}

// Change says what moved in a repository since the last pass.
type Change struct {
	Path    string   `json:"path"`
	Owner   string   `json:"owner,omitempty"`
	Changed []string `json:"changed"`
}

// MaxRepos is the most repositories one watcher follows, and MaxPerOwner
// the most of one account's: one account's panes never push another's
// repositories out.
const (
	MaxRepos    = 200
	MaxPerOwner = 50
)

// maxRefs is the most entries one repository's refs are read to: past it,
// the refs only count as moved when packed-refs or the top folders do.
const maxRefs = 2000

// Watcher finds repositories every Rescan and reports what moved in them at
// each Pass.
type Watcher struct {
	Local  remote.Client
	GOOS   string
	Proc   string
	Rescan time.Duration
	Now    func() time.Time
	// Find, when set, replaces finding the repositories from tmux.
	Find func(context.Context) []Repo

	repos   []Repo
	scanned time.Time
	seen    map[string]map[string]string
	names   map[string]string
}

// New watches the repositories of the sessions on this machine.
func New(goos string) *Watcher {
	return &Watcher{Local: remote.Local(), GOOS: goos, Proc: "/proc", Rescan: 10 * time.Second, Now: time.Now}
}

// Pass compares each repository with the last pass. A repository seen for
// the first time is where it starts: it moved nothing.
func (w *Watcher) Pass(ctx context.Context) []Change {
	if w.scanned.IsZero() || w.Now().Sub(w.scanned) >= w.Rescan {
		w.repos, w.scanned = w.find(ctx), w.Now()
	}
	if w.seen == nil {
		w.seen = map[string]map[string]string{}
	}
	var out []Change
	now := map[string]map[string]string{}
	for _, r := range w.repos {
		marks, ok := Marks(r.Path)
		if !ok {
			if before, known := w.seen[r.Path]; known {
				now[r.Path] = before
			}
			continue
		}
		now[r.Path] = marks
		before, known := w.seen[r.Path]
		if !known {
			continue
		}
		var changed []string
		for _, kind := range []string{Head, Index, Refs} {
			if before[kind] != marks[kind] {
				changed = append(changed, kind)
			}
		}
		if len(changed) > 0 {
			out = append(out, Change{Path: r.Path, Owner: r.Owner, Changed: changed})
		}
	}
	w.seen = now
	return out
}

func (w *Watcher) find(ctx context.Context) []Repo {
	if w.Find != nil {
		return w.Find(ctx)
	}
	var dirs []Repo
	if w.GOOS == "darwin" {
		dirs = w.macDirs(ctx)
	} else {
		dirs = w.procDirs()
	}
	return Roots(dirs)
}

// Roots turns working directories into the repositories they are in, each
// once, at most MaxRepos.
func Roots(dirs []Repo) []Repo {
	seen := map[string]bool{}
	var out []Repo
	for _, d := range dirs {
		root, ok := root(d.Path)
		if !ok || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, Repo{Path: root, Owner: d.Owner})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Owner != out[j].Owner {
			return out[i].Owner < out[j].Owner
		}
		return out[i].Path < out[j].Path
	})
	perOwner := map[string]int{}
	kept := out[:0]
	for _, r := range out {
		if perOwner[r.Owner] >= MaxPerOwner || len(kept) >= MaxRepos {
			continue
		}
		perOwner[r.Owner]++
		kept = append(kept, r)
	}
	return kept
}

// root is the top of the work tree dir is in.
func root(dir string) (string, bool) {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return "", false
	}
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// gitDirs is where a work tree's own files are (HEAD, index) and where the
// shared refs are: the same folder, except in a linked worktree. Both must
// belong to whoever owns the work tree: a sentinel running as root never
// follows an account's .git file or commondir to a folder that is not the
// account's.
func gitDirs(work string) (own, common string, ok bool) {
	workUID, ok := ownerUID(work)
	if !ok {
		return "", "", false
	}
	dotgit := filepath.Join(work, ".git")
	info, err := os.Lstat(dotgit)
	if err != nil {
		return "", "", false
	}
	own = dotgit
	if info.Mode().IsRegular() {
		body, ok := readSmall(dotgit)
		if !ok {
			return "", "", false
		}
		target, found := strings.CutPrefix(strings.TrimSpace(string(body)), "gitdir: ")
		if !found {
			return "", "", false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(work, target)
		}
		own = filepath.Clean(target)
	} else if !info.IsDir() {
		return "", "", false
	}
	common = own
	if body, ok := readSmall(filepath.Join(own, "commondir")); ok {
		c := strings.TrimSpace(string(body))
		if !filepath.IsAbs(c) {
			c = filepath.Join(own, c)
		}
		common = filepath.Clean(c)
	}
	for _, dir := range []string{own, common} {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", "", false
		}
		if uid, ok := ownerUID(dir); !ok || uid != workUID {
			return "", "", false
		}
	}
	return own, common, true
}

// readSmall reads a small regular file. It opens without blocking and
// checks what it opened, so a FIFO or a device put in place of a git file
// is refused, and it reads at most 4 KiB.
func readSmall(path string) ([]byte, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(f, 4096))
	return body, err == nil
}

func ownerUID(path string) (uint32, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

// Marks is a repository's HEAD, index and refs, each as a short mark that
// changes when the files under it do.
func Marks(work string) (map[string]string, bool) {
	own, common, ok := gitDirs(work)
	if !ok {
		return nil, false
	}
	head := sha256.New()
	_, _ = io.WriteString(head, stamp(filepath.Join(own, "HEAD")))
	if body, ok := readSmall(filepath.Join(own, "HEAD")); ok {
		if ref, found := strings.CutPrefix(strings.TrimSpace(string(body)), "ref: "); found && safeRef(ref) {
			_, _ = io.WriteString(head, "|"+ref+"|"+stamp(filepath.Join(common, ref)))
		}
	}
	refs := sha256.New()
	_, _ = io.WriteString(refs, stamp(filepath.Join(common, "packed-refs")))
	walkRefs(refs, filepath.Join(common, "refs"))
	index := sha256.New()
	_, _ = io.WriteString(index, stamp(filepath.Join(own, "index")))
	return map[string]string{Head: short(head), Index: short(index), Refs: short(refs)}, true
}

// walkRefs adds the folders and files under refs to h, reading at most
// maxRefs entries, a folder at a time. Every folder's own time counts, so a
// ref past the limit still moves the mark when its folder changes.
func walkRefs(h io.Writer, dir string) {
	count := 0
	queue := []string{dir}
	for len(queue) > 0 && count < maxRefs {
		d := queue[0]
		queue = queue[1:]
		_, _ = io.WriteString(h, d+stamp(d))
		f, err := os.Open(d)
		if err != nil {
			continue
		}
		for count < maxRefs {
			entries, err := f.ReadDir(256)
			for _, e := range entries {
				count++
				path := filepath.Join(d, e.Name())
				switch {
				case e.IsDir():
					queue = append(queue, path)
				case e.Type().IsRegular():
					_, _ = io.WriteString(h, path+stamp(path))
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
}

func short(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)[:8]) }

func safeRef(ref string) bool {
	return strings.HasPrefix(ref, "refs/") && !strings.Contains(ref, "..")
}

func stamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "-"
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(info.Size(), 10) + ";"
}

// procDirs is the working directory of every process under a tmux server,
// read from /proc.
func (w *Watcher) procDirs() []Repo {
	entries, err := os.ReadDir(w.Proc)
	if err != nil {
		return nil
	}
	type proc struct{ ppid, uid, comm, exe string }
	procs := map[string]proc{}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		body, err := os.ReadFile(filepath.Join(w.Proc, e.Name(), "status"))
		if err != nil {
			continue
		}
		var p proc
		for _, line := range strings.Split(string(body), "\n") {
			name, rest, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			fields := strings.Fields(rest)
			switch name {
			case "Name":
				p.comm = strings.TrimSpace(rest)
			case "PPid":
				if len(fields) > 0 {
					p.ppid = fields[0]
				}
			case "Uid":
				if len(fields) > 0 {
					p.uid = fields[0]
				}
			}
		}
		if strings.HasPrefix(p.comm, "tmux") {
			// A process names itself: only the binary it runs says it is tmux.
			if exe, err := os.Readlink(filepath.Join(w.Proc, e.Name(), "exe")); err == nil {
				p.exe = filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
			}
		}
		procs[e.Name()] = p
	}
	isTmux := func(p proc) bool { return p.exe == "tmux" }
	underTmux := func(pid string) bool {
		self := procs[pid]
		for range 64 {
			p, ok := procs[pid]
			if !ok {
				return false
			}
			parent, ok := procs[p.ppid]
			if !ok {
				return false
			}
			if isTmux(parent) {
				return parent.uid == self.uid
			}
			pid = p.ppid
		}
		return false
	}
	mine := strconv.Itoa(os.Getuid())
	var out []Repo
	for pid, p := range procs {
		if isTmux(p) || !underTmux(pid) || (mine != "0" && p.uid != mine) {
			continue
		}
		cwd, err := os.Readlink(filepath.Join(w.Proc, pid, "cwd"))
		if err != nil {
			continue
		}
		out = append(out, Repo{Path: cwd, Owner: w.nameOf(p.uid)})
	}
	return out
}

// macDirs is the working directory of every process under a tmux server,
// from ps and lsof.
func (w *Watcher) macDirs(ctx context.Context) []Repo {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := w.Local.Run(ctx, "ps -axo pid=,ppid=,user=,comm=")
	if err != nil {
		return nil
	}
	pids := UnderTmux(out)
	if os.Getuid() != 0 {
		if me, err := user.Current(); err == nil {
			for pid, owner := range pids {
				if owner != me.Username {
					delete(pids, pid)
				}
			}
		}
	}
	if len(pids) == 0 {
		return nil
	}
	list := make([]string, 0, len(pids))
	for pid := range pids {
		list = append(list, pid)
	}
	sort.Strings(list)
	cwds, _ := w.Local.Run(ctx, "lsof -a -d cwd -Fpn -p "+strings.Join(list, ","))
	var repos []Repo
	pid := ""
	for _, line := range strings.Split(cwds, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid = line[1:]
		case 'n':
			repos = append(repos, Repo{Path: line[1:], Owner: pids[pid]})
		}
	}
	return repos
}

// UnderTmux reads `ps -axo pid=,ppid=,user=,comm=` and returns every process
// below a tmux server, with its account.
func UnderTmux(ps string) map[string]string {
	type proc struct{ ppid, user, comm string }
	procs := map[string]proc{}
	for _, line := range strings.Split(ps, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		procs[fields[0]] = proc{ppid: fields[1], user: fields[2], comm: filepath.Base(strings.Join(fields[3:], " "))}
	}
	out := map[string]string{}
	for pid, p := range procs {
		if p.comm == "tmux" {
			continue
		}
		cur := pid
		for range 64 {
			c, ok := procs[cur]
			if !ok {
				break
			}
			parent, ok := procs[c.ppid]
			if !ok {
				break
			}
			if parent.comm == "tmux" {
				if parent.user == p.user {
					out[pid] = p.user
				}
				break
			}
			cur = c.ppid
		}
	}
	return out
}

func (w *Watcher) nameOf(uid string) string {
	if w.names == nil {
		w.names = map[string]string{}
	}
	if name, ok := w.names[uid]; ok {
		return name
	}
	u, err := user.LookupId(uid)
	if err != nil {
		return ""
	}
	w.names[uid] = u.Username
	return u.Username
}

// String names a change for a log line.
func (c Change) String() string {
	return fmt.Sprintf("%s (%s): %s", c.Path, c.Owner, strings.Join(c.Changed, ","))
}
