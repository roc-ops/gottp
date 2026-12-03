package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/roc-ops/gottp/guard"
	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

// gottp anonymize is a person step (library.PersonSteps): never offer it
// over MCP.
//
// The key, the originals and the reverse mapping live outside the library,
// in the user config folder (os.UserConfigDir):
//
//	<config>/gottp/keys/<library id>                    the key (0600)
//	<config>/gottp/keys/<library id>.library            the library root the key was
//	                                                     made, imported or last confirmed for
//	<config>/gottp/originals/<library id>/<run>/         one anonymization (0700):
//	    mapping.json                                     the reverse mapping
//	    files/<library-relative path>                    each original file (--in-place)
//	<config>/gottp/reports/<library id>/<run>.json      a refusal's local failure report
//
// Every folder is 0700 and every file 0600, written atomically. The key is
// never printed, nor put in any result or error.

// configRoot returns <user config dir>/gottp.
func configRoot() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", broken("can't find the user config folder for the anonymizer key: %v", err)
	}
	return filepath.Join(dir, "gottp"), nil
}

// privateDir makes dir and every folder from base down to it, each 0700.
func privateDir(base, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for d := dir; ; d = filepath.Dir(d) {
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
		if d == base || filepath.Dir(d) == d {
			return nil
		}
	}
}

// writePrivate atomically writes a new 0600 file: through a temporary file
// in its folder, synced, then linked into place, so it never overwrites.
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gottp-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return broken("refusing to overwrite %s", path)
		}
		if _, statErr := os.Lstat(path); statErr == nil {
			return broken("refusing to overwrite %s", path)
		}
		return os.Rename(tmp.Name(), path)
	}
	return nil
}

// libraryID reads the library's id from library.yaml.
func libraryIDOf(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, library.LibraryFile))
	if err != nil {
		return "", broken("%v", err)
	}
	c, err := library.ParseConfig(data)
	if err != nil {
		return "", broken("%s: %v", filepath.Join(root, library.LibraryFile), err)
	}
	return c.ID, nil
}

func keyPath(cfg, id string) string { return filepath.Join(cfg, "keys", id) }

// readKey reads the library's key, failing loudly when there is none.
func readKey(cfg, id string) ([]byte, error) {
	p := keyPath(cfg, id)
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, broken("no anonymizer key for library %s (looked for %s). Create one with 'gottp anonymize key new' (its fakes won't match any made with another key), or import the key used before with 'gottp anonymize key import <file>'", id, p)
	}
	if err != nil {
		return nil, broken("%v", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, broken("the anonymizer key %s is not a regular file", p)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, broken("the anonymizer key %s can be read by other users (mode %04o); make it private first: chmod 600 %s", p, fi.Mode().Perm(), p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, broken("%v", err)
	}
	key, err := guard.DecodeKey(data)
	if err != nil {
		return nil, broken("%s: %v", p, err)
	}
	return key, nil
}

// keyLibraryPath is where the key store records the library a key was
// made, imported or last confirmed for: the library root's absolute path
// (symbolic links resolved) and a newline.
func keyLibraryPath(cfg, id string) string { return filepath.Join(cfg, "keys", id+".library") }

// canonicalRoot is root as the key store records it.
func canonicalRoot(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		return r
	}
	return filepath.Clean(root)
}

// recordKeyLibrary records root as the library the key of id is for,
// replacing any earlier record (atomically, 0600).
func recordKeyLibrary(cfg, id, root string) error {
	if err := privateDir(cfg, filepath.Join(cfg, "keys")); err != nil {
		return err
	}
	return replacePrivate(keyLibraryPath(cfg, id), []byte(canonicalRoot(root)+"\n"))
}

// replacePrivate atomically writes a 0600 file, replacing it if it exists:
// through a temporary file in its folder, synced, then renamed into place.
func replacePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gottp-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReuseKeyFlag is the flag that lets a command anonymize a library with a
// key made for another library with the same id.
const ReuseKeyFlag = "reuse-key"

// libraryKey reads the key of the library at root (by its id) for
// anonymizing it. The id is only what library.yaml says, and a zip or a
// copy can claim any id: when the key was made, imported or last
// confirmed for another library root, or has no record of one, it
// refuses, unless reuse (--reuse-key) says this is the same library; then
// it records root as the key's library (unless dryRun, which writes
// nothing).
func libraryKey(cfg, id, root string, reuse, dryRun bool) ([]byte, error) {
	key, err := readKey(cfg, id)
	if err != nil {
		return nil, err
	}
	here := canonicalRoot(root)
	var was string
	data, err := os.ReadFile(keyLibraryPath(cfg, id))
	switch {
	case err == nil:
		was = strings.TrimSpace(string(data))
	case !errors.Is(err, fs.ErrNotExist):
		return nil, broken("%v", err)
	}
	if was == here {
		return key, nil
	}
	if !reuse {
		made := "has no record of the library it was made for (it was made before gottp kept one)"
		if was != "" {
			made = fmt.Sprintf("was made, imported or last confirmed for the library at %s", was)
		}
		return nil, broken("the anonymizer key for library id %s %s, not this one at %s. A library's id is only what its library.yaml says, and a zip or a copy can carry any id: anonymizing a library someone else made with your key would show them the fakes your key gives values they chose, so they could recognise those values in what you publish. If this is the same library (moved, or a fresh clone), pass --%s; gottp then records this folder as the key's library", id, made, here, ReuseKeyFlag)
	}
	if !dryRun {
		if err := recordKeyLibrary(cfg, id, root); err != nil {
			return nil, err
		}
	}
	return key, nil
}

// writeKey stores a key for the library; it never overwrites one.
func writeKey(cfg, id string, key []byte) (string, error) {
	data, err := guard.EncodeKey(key)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cfg, "keys")
	if err := privateDir(cfg, dir); err != nil {
		return "", err
	}
	p := keyPath(cfg, id)
	return p, writePrivate(p, data)
}

func runAnonymize(ctx context.Context, e *env, args []string) error {
	if len(args) > 0 && args[0] == "key" {
		return runAnonymizeKey(ctx, e, args[1:])
	}
	fl := e.flags()
	libFlag := libraryFlag(fl)
	inPlace := fl.Bool("in-place", false, "rewrite the library's samples, version evidence and approved outputs (for a library you'll commit)")
	out := fl.String("out", "", "write an anonymized copy of the library to this new folder, leaving the library as it is")
	discard := fl.Bool("discard-originals", false, "drop the originals and the reverse mapping instead of keeping them in the user config folder")
	by := fl.String("by", "", "who anonymizes, recorded with the fakes in guard.yaml (default: git config user.name)")
	dryRun := fl.Bool("dry-run", false, "run every check (with no paths, also gottp mcp --anonymize's final check) and show what would be written, and write nothing")
	reuse := fl.Bool(ReuseKeyFlag, false, "use the key of this library's id although it was made for another library folder (a moved library, or a fresh clone), and record this folder as its library")
	pos, err := e.parse(fl, args, -1)
	if err != nil {
		return err
	}
	if *inPlace == (*out != "") {
		return broken("say where the anonymized files go: --in-place or --out <dir> (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	id, err := libraryIDOf(root)
	if err != nil {
		return err
	}
	cfg, err := configRoot()
	if err != nil {
		return err
	}
	key, err := libraryKey(cfg, id, root, *reuse, *dryRun)
	if err != nil {
		return err
	}
	var outDir string
	if *out != "" {
		if outDir, err = checkOutDir(root, e.abs(*out)); err != nil {
			return err
		}
	}
	if *by == "" {
		name, err := gitOutput(ctx, root, "config", "user.name")
		*by = strings.TrimSpace(name)
		if err != nil || *by == "" {
			return broken("who is anonymizing? pass --by <name>, or set git config user.name")
		}
	}
	at := e.now().UTC().Truncate(time.Second).Format(time.RFC3339)
	digest, err := library.Digest(os.DirFS(root))
	if err != nil {
		return broken("library %s: %v", root, err)
	}
	paths, _ := selectionPaths(pos)
	res, err := guard.Anonymize(os.DirFS(root), &guard.AnonymizeOptions{Key: key, Paths: paths, By: *by, At: at})
	if err != nil {
		return broken("%v", err)
	}
	res.SetLibrary(id, digest)

	if res.Refused {
		var report string
		if !*dryRun {
			if report, err = writeAnonymizeReport(cfg, id, at, res.Report); err != nil {
				return err
			}
		}
		if e.format == "json" {
			if err := e.guardedJSON(root, res, id, digest); err != nil {
				return err
			}
		} else {
			e.printAnonymize(res, root, *dryRun)
		}
		if report != "" {
			fmt.Fprintf(e.inv.Stderr, "gottp anonymize: refused, nothing was written. The local failure report, with the real values, is %s (keep it on this machine).\n", report)
		} else {
			fmt.Fprintf(e.inv.Stderr, "gottp anonymize: refused, nothing was written.\n")
		}
		return &exitError{code: ExitCheckFailed}
	}

	var copied []library.File
	if outDir != "" {
		// Everything written to --out leaves the library's protection: the
		// guard checks the whole copy first, and a block writes nothing.
		if copied, err = anonymizedCopy(root, res.Files); err != nil {
			return err
		}
		if err := e.guardCopy(root, copied, outDir); err != nil {
			return err
		}
	}
	var stored string
	if !*dryRun {
		if now, err := library.Digest(os.DirFS(root)); err != nil || now != digest {
			return &exitError{code: ExitCheckFailed, msg: "the library's files changed while gottp anonymize read them, so nothing was written: run it again"}
		}
		if !*discard {
			if stored, err = storeOriginals(cfg, id, at, res, *inPlace); err != nil {
				return err
			}
		}
		if *inPlace {
			if err := replaceFiles(root, guardFilesFirst(res.Files), false); err != nil {
				var we *writeError
				if errors.As(err, &we) && len(we.written) > 0 {
					where := "the originals were dropped (--discard-originals), so restore them from version control"
					if stored != "" {
						where = "the originals are in " + stored + " (files/ holds each one at its library path)"
					}
					return fmt.Errorf("%w. The library is partly anonymized: %s", err, where)
				}
				return err
			}
		} else {
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return err
			}
			if err := writeFiles(outDir, copied, false); err != nil {
				return err
			}
		}
	}
	var final []string
	if *dryRun && len(paths) == 0 {
		if final, err = finalCheckLines(os.DirFS(root), res.Files); err != nil {
			return err
		}
	}
	if e.format == "json" {
		for _, l := range final {
			fmt.Fprintln(e.inv.Stderr, l)
		}
		return e.guardedJSON(root, res, id, digest)
	}
	e.printAnonymize(res, root, *dryRun)
	for _, l := range final {
		e.printf("%s\n", l)
	}
	dest := root
	if outDir != "" {
		dest = outDir
	}
	verb := "wrote"
	if *dryRun {
		verb = "would write"
	}
	for _, f := range res.Files {
		e.printf("%s %s\n", verb, filepath.Join(dest, filepath.FromSlash(f.Path)))
	}
	if outDir != "" && !*dryRun {
		e.printf("copied the rest of the library to %s\n", outDir)
	}
	switch {
	case *dryRun:
	case *discard:
		e.printf("the originals and the reverse mapping were dropped (--discard-originals)\n")
	case *inPlace:
		e.printf("the originals and the reverse mapping are in %s (outside the library; keep them on this machine)\n", stored)
	default:
		e.printf("the reverse mapping is in %s (outside the library; keep it on this machine)\n", stored)
	}
	return nil
}

// finalCheckLines runs, over the library at fsys with the anonymized files
// over it, the final check gottp mcp --anonymize runs before it serves
// anything (guard.FinalCheck), on the same files: every file of each
// parser but a model-made, unapproved one (which MCP never serves), with
// the values the guard finds in the raw samples, version evidence and
// approved outputs of the parsers that load. It returns one line per hit,
// naming the file, the kind and the masked value, so a person can see why
// MCP leaves a parser out.
func finalCheckLines(fsys fs.FS, files []parser.File) ([]string, error) {
	var checked, sources []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != "." && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		if d.IsDir() || d.Name() != parser.ManifestFile {
			return nil
		}
		dir := path.Dir(p)
		pr, err := parser.Load(fsys, dir)
		if err != nil {
			checked = append(checked, dir)
			return nil
		}
		if library.ModelMadeUnapproved(pr.Manifest) {
			return nil
		}
		checked = append(checked, dir)
		for _, sm := range pr.Samples {
			for _, f := range []string{sm.Path, sm.VersionEvidencePath, sm.ExpectedPath} {
				if f != "" {
					sources = append(sources, f)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, broken("the final check can't read the library: %v", err)
	}
	if len(sources) == 0 {
		return nil, nil
	}
	_, values, err := guard.ScanValues(fsys, &guard.Options{Paths: slices.Compact(sorted(sources))})
	if err != nil {
		return nil, broken("the final check can't scan the library: %v", err)
	}
	snap := guard.OverlayFS(fsys, files)
	var check []string
	err = fs.WalkDir(snap, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			for _, dir := range checked {
				if strings.HasPrefix(p, dir+"/") {
					check = append(check, p)
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, broken("the final check can't read the library: %v", err)
	}
	hits, err := guard.FinalCheck(snap, values, check, nil)
	if err != nil {
		return nil, broken("the final check can't read the library: %v", err)
	}
	var out []string
	for _, h := range hits {
		where := h.File
		if h.InName {
			where += " (in its name)"
		}
		out = append(out, fmt.Sprintf("FINAL CHECK %s: holds a %s value (%s), so gottp mcp --anonymize leaves its parser out", where, h.Kind, h.Preview))
	}
	return slices.Compact(out), nil
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

// guardFilesFirst orders the files so each guard.yaml is renamed into place
// first: the fakes are accepted before they appear, so a crash part way
// leaves no fake the guard blocks. (replaceFiles still renames manifests
// last.)
func guardFilesFirst(files []parser.File) []parser.File {
	out := make([]parser.File, 0, len(files))
	for _, first := range []bool{true, false} {
		for _, f := range files {
			if (path.Base(f.Path) == guard.FileName) == first {
				out = append(out, f)
			}
		}
	}
	return out
}

// guardCopy runs the sample guard over the whole anonymized copy, as it
// would be written to out: a finding blocks (exit 3) and a problem breaks
// (exit 2), and either way nothing is written.
func (e *env) guardCopy(root string, files []library.File, out string) error {
	snap := guard.OverlayFS(os.DirFS(root), files)
	res, err := guard.Scan(snap, &guard.Options{})
	if err != nil {
		return broken("the sample guard can't check the copy for --out: %v", err)
	}
	if res.Passed {
		return nil
	}
	res.SetLibrary(libraryIdentity(snap))
	fmt.Fprintf(e.inv.Stderr, "gottp anonymize: the sample guard blocks the copy for --out %s, so nothing was written. Anonymize or accept these first (the files not selected are copied as they are):\n", out)
	e.printGuard(e.inv.Stderr, res, false)
	return guardExit(res)
}

// printAnonymize writes a result as text: the samples, or the failures.
func (e *env) printAnonymize(res *guard.AnonymizeResult, root string, dryRun bool) {
	for _, f := range res.Failures {
		e.printf("REFUSED %s (%s): %s\n", f.Path, f.Check, f.Message)
	}
	for _, s := range res.Skipped {
		e.printf("skipped %s/samples/%s: already anonymized\n", s.Parser, s.Sample)
	}
	if res.Refused {
		return
	}
	for _, s := range res.Samples {
		e.printf("anonymized %s/samples/%s: %d %s replaced\n", s.Parser, s.Sample, s.Replaced, plural(s.Replaced, "value", "values"))
	}
	what := "anonymized"
	if dryRun {
		what = "would anonymize"
	}
	e.printf("%s %d %s with rules version %d: %d %s replaced, %d accepted %s kept; the self-check passed.\n",
		what, len(res.Samples), plural(len(res.Samples), "sample", "samples"), res.RulesVersion,
		res.Replaced, plural(res.Replaced, "value", "values"), res.Kept, plural(res.Kept, "value", "values"))
}

// checkOutDir checks --out: outside the library, and new or empty.
func checkOutDir(root, out string) (string, error) {
	if rel, err := filepath.Rel(root, out); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return "", broken("--out %s is inside the library; write the anonymized copy outside it", out)
	}
	ents, err := os.ReadDir(out)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", broken("--out %s: %v", out, err)
	case len(ents) > 0:
		return "", broken("refusing to write into %s: it isn't empty", out)
	}
	return out, nil
}

// anonymizedCopy returns the library with the anonymized files in place of
// theirs: every file but a .git folder, for --out.
func anonymizedCopy(root string, files []parser.File) ([]library.File, error) {
	repl := map[string][]byte{}
	for _, f := range files {
		repl[f.Path] = f.Data
	}
	var all []library.File
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return broken("%s is not a regular file, so it can't be copied", filepath.Join(root, filepath.FromSlash(p)))
		}
		data, ok := repl[p]
		if !ok {
			if data, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(p))); err != nil {
				return err
			}
		}
		delete(repl, p)
		all = append(all, library.File{Path: p, Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for p, data := range repl {
		all = append(all, library.File{Path: p, Data: data})
	}
	return all, nil
}

// mappingFile is mapping.json: the reverse mapping of one anonymization.
type mappingFile struct {
	LibraryID     string              `json:"library_id"`
	LibraryDigest string              `json:"library_digest"`
	RulesVersion  int                 `json:"rules_version"`
	At            string              `json:"at"`
	InPlace       bool                `json:"in_place"`
	Files         []string            `json:"files"`
	Replacements  []guard.Replacement `json:"replacements"`
}

// storeOriginals keeps the reverse mapping, and with in-place the original
// files, in a new run folder under the originals store, and returns it.
func storeOriginals(cfg, id, at string, res *guard.AnonymizeResult, inPlace bool) (string, error) {
	base := filepath.Join(cfg, "originals", id)
	if err := privateDir(cfg, base); err != nil {
		return "", err
	}
	run, err := os.MkdirTemp(base, strings.NewReplacer("-", "", ":", "").Replace(at)+"-")
	if err != nil {
		return "", err
	}
	if err := os.Chmod(run, 0o700); err != nil {
		return "", err
	}
	m := mappingFile{LibraryID: id, LibraryDigest: res.LibraryDigest, RulesVersion: res.RulesVersion, At: at, InPlace: inPlace, Files: res.Changed, Replacements: res.Mapping}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	if err := writePrivate(filepath.Join(run, "mapping.json"), append(data, '\n')); err != nil {
		return "", err
	}
	if inPlace {
		for _, o := range res.Originals {
			if o.Data == nil {
				continue // a file that didn't exist (a new guard.yaml)
			}
			target := filepath.Join(run, "files", filepath.FromSlash(o.Path))
			if !filepath.IsLocal(filepath.Join("files", filepath.FromSlash(o.Path))) {
				return "", fmt.Errorf("refusing to store %q", o.Path)
			}
			if err := privateDir(run, filepath.Dir(target)); err != nil {
				return "", err
			}
			if err := writePrivate(target, o.Data); err != nil {
				return "", err
			}
		}
	}
	return run, nil
}

// writeAnonymizeReport writes a refusal's local failure report and returns
// its path.
func writeAnonymizeReport(cfg, id, at string, rep *guard.AnonymizeReport) (string, error) {
	dir := filepath.Join(cfg, "reports", id)
	if err := privateDir(cfg, dir); err != nil {
		return "", err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return "", err
	}
	// CreateTemp makes a new 0600 file with a unique name.
	f, err := os.CreateTemp(dir, "anonymize-"+strings.NewReplacer("-", "", ":", "").Replace(at)+"-*.json")
	if err != nil {
		return "", err
	}
	if _, err := f.Write(b.Bytes()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), f.Close()
}

func runAnonymizeKey(_ context.Context, e *env, args []string) error {
	e.cmd.name = "anonymize key"
	e.cmd.args = "[--library <dir>] new | export <file> | import <file>"
	e.cmd.summary = "create, export or import the library's anonymizer key, kept in the user config folder"
	fl := e.flags()
	libFlag := libraryFlag(fl)
	pos, err := e.parse(fl, args, 2)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return broken("want new, export <file> or import <file> (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	id, err := libraryIDOf(root)
	if err != nil {
		return err
	}
	cfg, err := configRoot()
	if err != nil {
		return err
	}
	kp := keyPath(cfg, id)
	report := func(action, file string) error {
		if e.format == "json" {
			return e.json(struct {
				Action    string `json:"action"`
				File      string `json:"file,omitempty"`
				KeyFile   string `json:"key_file"`
				LibraryID string `json:"library_id"`
			}{action, file, kp, id})
		}
		return nil
	}
	switch op := pos[0]; {
	case op == "new" && len(pos) == 1:
		if _, err := os.Lstat(kp); err == nil {
			return broken("library %s already has an anonymizer key (%s); gottp never replaces one", id, kp)
		}
		key, err := guard.NewKey()
		if err != nil {
			return err
		}
		if _, err := writeKey(cfg, id, key); err != nil {
			return err
		}
		if err := recordKeyLibrary(cfg, id, root); err != nil {
			return err
		}
		fmt.Fprintf(e.inv.Stderr, "gottp anonymize key: warning: created a new anonymizer key for library %s. Fakes made with it won't match any made with another key; if this library was anonymized before, import that key instead. Export it (gottp anonymize key export <file>) to keep a copy.\n", id)
		if e.format != "json" {
			e.printf("created the anonymizer key for library %s at %s\n", id, kp)
		}
		return report("new", "")
	case op == "export" && len(pos) == 2:
		key, err := readKey(cfg, id)
		if err != nil {
			return err
		}
		target := e.abs(pos[1])
		if rel, err := filepath.Rel(root, target); err == nil && filepath.IsLocal(rel) {
			return broken("%s is inside the library: the key must never be in it", target)
		}
		data, err := guard.EncodeKey(key)
		if err != nil {
			return err
		}
		if err := writePrivate(target, data); err != nil {
			return err
		}
		if e.format != "json" {
			e.printf("exported the anonymizer key of library %s to %s (mode 0600; keep it private)\n", id, target)
		}
		return report("export", target)
	case op == "import" && len(pos) == 2:
		src := e.abs(pos[1])
		data, err := os.ReadFile(src)
		if err != nil {
			return broken("%v", err)
		}
		key, err := guard.DecodeKey(data)
		if err != nil {
			return broken("%s: %v", src, err)
		}
		if _, err := os.Lstat(kp); err == nil {
			have, err := readKey(cfg, id)
			if err != nil {
				return err
			}
			if !bytes.Equal(have, key) {
				return broken("library %s already has a different anonymizer key (%s); gottp never replaces one", id, kp)
			}
			// Importing the key for this library is a person saying it
			// is this library's.
			if err := recordKeyLibrary(cfg, id, root); err != nil {
				return err
			}
			if e.format != "json" {
				e.printf("library %s already has this anonymizer key\n", id)
			}
			return report("import", src)
		}
		if _, err := writeKey(cfg, id, key); err != nil {
			return err
		}
		if err := recordKeyLibrary(cfg, id, root); err != nil {
			return err
		}
		if e.format != "json" {
			e.printf("imported the anonymizer key of library %s to %s\n", id, kp)
		}
		return report("import", src)
	}
	return broken("want new, export <file> or import <file> (usage: gottp %s %s)", e.cmd.name, e.cmd.args)
}
