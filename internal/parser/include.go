package parser

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/roc-ops/gottp/internal/input"
	"github.com/roc-ops/gottp/internal/sandbox"
)

// readIncludeFiles reads the files the include= attribute of a <vars> or
// <lookup> tag names, as Python TTP's load_files finds them: a file
// (absolute, relative to the working directory, or else inside the
// TTP_TEMPLATES_DIR directory; see ReadTemplateFile), or a directory
// relative to the working directory, whose files are all read, in name
// order. A path that names neither is an error: Python TTP then loads the
// path's own text as the tag's data, which fails or loads garbage. An
// enabled policy (the Sandbox option) refuses, before it reads anything.
func readIncludeFiles(p sandbox.Policy, tag, path string) ([]string, error) {
	p = p.For(fmt.Sprintf("<%s include=%q> reads files", tag, path))
	if p.Skipping() {
		return nil, nil
	}
	if err := p.Check(); err != nil {
		return nil, err
	}
	content, found, err := ReadTemplateFile(p, path)
	if err != nil {
		return nil, fmt.Errorf("<%s include=%q>: %w", tag, path, err)
	}
	if found {
		return []string{content}, nil
	}
	if info, err := p.Stat(path); err == nil && info.IsDir() {
		files, err := input.ListDir(p, path, nil, nil)
		if err != nil {
			return nil, fmt.Errorf("<%s include=%q>: %w", tag, path, err)
		}
		texts := make([]string, 0, len(files))
		for _, f := range files {
			b, err := p.ReadFile(f)
			if err != nil {
				return nil, fmt.Errorf("<%s include=%q>: %w", tag, path, err)
			}
			texts = append(texts, string(b))
		}
		return texts, nil
	}
	if runtime.GOOS == "js" {
		// The browser editor (editor/wasm) has no file system.
		return nil, fmt.Errorf("<%s include=%q>: no file at that path (in the browser gottp can't read files, so include= works only where gottp runs with a file system)", tag, path)
	}
	msg := "no file or directory at that path"
	if dir := p.Getenv("TTP_TEMPLATES_DIR"); dir != "" && !filepath.IsAbs(strings.TrimPrefix(path, "ttp://")) {
		msg += fmt.Sprintf(" or in TTP_TEMPLATES_DIR (%s)", dir)
	}
	return nil, fmt.Errorf("<%s include=%q>: %s", tag, path, msg)
}
