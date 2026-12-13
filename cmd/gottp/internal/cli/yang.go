package cli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	iyang "github.com/roc-ops/gottp/internal/yang"
	"github.com/roc-ops/gottp/library"
)

// yangCommands are the subcommands of gottp yang.
var yangCommands = []command{
	{"yang tree", "[--library <dir>] [--yang-dir <dir>]... [--path <schema path>] <module file> | <module>[@<revision>]", "print a YANG module's RFC 8340 tree, as `pyang -f tree` prints it (with --format json, each node's details: type limits, defaults, description, source line, yang= binding); a module named, and every module a module imports or includes, is read from the module file's folder, the library's yang/ folder and --yang-dir; writes nothing", runYANGTree},
}

func runYANG(ctx context.Context, e *env, args []string) error {
	if len(args) > 0 {
		for _, c := range yangCommands {
			if c.name == "yang "+args[0] {
				e.cmd = c
				return c.run(ctx, e, args[1:])
			}
		}
	}
	if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help") {
		e.yangUsage(e.inv.Stdout)
		return errHelp
	}
	e.yangUsage(e.inv.Stderr)
	if len(args) == 0 {
		return broken("want a subcommand")
	}
	return broken("unknown subcommand %q", args[0])
}

func (e *env) yangUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	for _, c := range yangCommands {
		fmt.Fprintf(w, "  gottp %s %s\n      %s\n", c.name, c.args, c.summary)
	}
}

// moduleDir is a folder modules are looked up in, and how to name it.
type moduleDir struct {
	fsys fs.FS
	name string
}

// runYANGTree prints the tree of a module file, or of a module found by
// name, cut to --path when given.
func runYANGTree(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	yangDirs := yangDirFlag(fl)
	path := fl.String("path", "", "print only the nodes on this schema node path (such as /system/server; module prefixes may be given) and everything under its last node")
	pos, err := e.parse(fl, args, 1)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return broken("name a module file or a module (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}

	// Folders to look modules up in: the module file's, the library's
	// yang/ folder (when there is a library), then each --yang-dir.
	var dirs []moduleDir
	var main iyang.Source
	file := e.abs(pos[0])
	isModuleFile := isFile(file)
	if isModuleFile {
		b, err := os.ReadFile(file)
		if err != nil {
			return broken("module file: %v", err)
		}
		main = iyang.Source{Content: string(b), Origin: "file '" + file + "'"}
		dirs = append(dirs, moduleDir{os.DirFS(filepath.Dir(file)), filepath.Dir(file)})
	}
	root := ""
	if *libFlag != "" {
		if root, err = e.findLibrary(*libFlag); err != nil {
			return err
		}
	} else if r, ok := walkUp(e.inv.Dir); ok {
		root = r
	}
	if root != "" {
		dirs = append(dirs, moduleDir{os.DirFS(filepath.Join(root, library.YANGDir)), filepath.Join(root, library.YANGDir)})
	}
	extra, err := e.yangDir(yangDirs)
	if err != nil {
		return err
	}
	for i, d := range extra {
		dirs = append(dirs, moduleDir{d, e.abs((*yangDirs)[i])})
	}

	lookup := func(name string) (iyang.Source, bool) {
		for _, d := range dirs {
			if src, ok := findModule(d, name, ""); ok {
				return src, true
			}
		}
		return iyang.Source{}, false
	}
	if isModuleFile {
		name, err := iyang.ExtractModuleName(main.Content)
		if err != nil {
			return broken("%s: %v", file, err)
		}
		main.Name = name
	} else {
		name, rev, _ := strings.Cut(pos[0], "@")
		if len(dirs) == 0 {
			return broken("%s is not a file, and there is no library (no library.yaml in %s or above) or --yang-dir to find a module of that name in", pos[0], e.inv.Dir)
		}
		found := false
		for _, d := range dirs {
			if main, found = findModule(d, name, rev); found {
				break
			}
		}
		if !found {
			var where []string
			for _, d := range dirs {
				where = append(where, d.name)
			}
			return broken("%s is not a file, nor a module in %s", pos[0], strings.Join(where, ", "))
		}
	}

	tree, err := iyang.BuildTree(main, lookup)
	if err != nil {
		return broken("%v", err)
	}
	if *path != "" {
		cut, ok := tree.Filter(*path)
		if !ok {
			return broken("--path %s names no node of %s %s", *path, tree.Keyword, tree.Module)
		}
		tree = cut
	}
	if e.format == "json" {
		return e.json(tree)
	}
	_, err = io.WriteString(e.inv.Stdout, tree.Text())
	return err
}

// findModule finds module name in d: <name>@<rev>.yang when rev is given,
// else <name>.yang or the latest <name>@<revision>.yang.
func findModule(d moduleDir, name, rev string) (iyang.Source, bool) {
	ents, err := fs.ReadDir(d.fsys, ".")
	if err != nil {
		return iyang.Source{}, false
	}
	var cands []string
	for _, ent := range ents {
		n := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(n, ".yang") {
			continue
		}
		stem := strings.TrimSuffix(n, ".yang")
		switch {
		case rev != "":
			if stem == name+"@"+rev {
				cands = append(cands, n)
			}
		case stem == name:
			cands = append(cands, n)
		case strings.HasPrefix(stem, name+"@"):
			cands = append(cands, n)
		}
	}
	if len(cands) == 0 {
		return iyang.Source{}, false
	}
	// The latest <name>@<revision>.yang wins; a bare <name>.yang only when
	// there is none.
	sort.Slice(cands, func(i, j int) bool {
		ai, aj := strings.Contains(cands[i], "@"), strings.Contains(cands[j], "@")
		if ai != aj {
			return !ai
		}
		return cands[i] < cands[j]
	})
	pick := cands[len(cands)-1]
	b, err := fs.ReadFile(d.fsys, pick)
	if err != nil {
		return iyang.Source{Name: name, Origin: "file '" + filepath.Join(d.name, pick) + "'", Err: err}, true
	}
	return iyang.Source{Name: name, Content: string(b), Origin: "file '" + filepath.Join(d.name, pick) + "'"}, true
}
