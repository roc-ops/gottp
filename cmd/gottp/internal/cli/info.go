package cli

import (
	"context"
	"os"
	"strconv"

	"github.com/roc-ops/gottp/library"
)

func runInfo(_ context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	if _, err := e.parse(fl, args, 0); err != nil {
		return err
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	info, err := library.ReadInfo(os.DirFS(root))
	if err != nil {
		return loadError(root, err)
	}
	if e.format == "json" {
		return e.json(info)
	}
	e.printf("name:           %s\n", info.Name)
	e.printf("id:             %s\n", info.ID)
	e.printf("format_version: %d\n", info.FormatVersion)
	e.printf("digest:         %s\n", info.Digest)
	e.printf("parsers:        %d\n", info.Parsers)
	for _, p := range info.Platforms {
		e.printf("\n%s (%s): %s\n", p.Path, p.Platform, count(p.Parsers))
		for _, v := range p.SoftwareVersions {
			sv := v.SoftwareVersion
			if sv == "" {
				sv = "no parsers"
			}
			e.printf("  %s (%s): %s\n", v.Path, sv, count(v.Parsers))
		}
	}
	return nil
}

func count(n int) string {
	if n == 1 {
		return "1 parser"
	}
	return strconv.Itoa(n) + " parsers"
}
