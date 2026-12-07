package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/roc-ops/gottp/cmd/gottp/internal/mcpserver"
	"github.com/roc-ops/gottp/parser"
)

// MCPConfig configures NewMCPServer, as gottp mcp's flags do.
type MCPConfig struct {
	// Library is the library root.
	Library string
	// AllowWrite offers save_parser.
	AllowWrite bool
	// Anonymize serves self-checked anonymized copies, with the library's
	// key from the user config folder; a missing key is an error.
	Anonymize bool
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// ParseTimeout bounds each parse; 0 is mcpserver.DefaultParseTimeout
	// (10 s).
	ParseTimeout time.Duration
	// YANGDir is a module folder for the parsers bound to a standard YANG
	// model (gottp mcp --yang-dir), or nil.
	YANGDirs []fs.FS
}

// NewMCPServer returns the MCP server gottp mcp runs, without running it:
// its tools write (save_parser) through the command line's atomic writer.
func NewMCPServer(cfg MCPConfig) (*mcp.Server, error) {
	if cfg.AllowWrite && cfg.Anonymize {
		return nil, broken("%s", mcpserver.WriteAnonymizeMessage)
	}
	opts := mcpserver.Options{Root: cfg.Library, AllowWrite: cfg.AllowWrite, Now: cfg.Now, ParseTimeout: cfg.ParseTimeout, YANGDirs: cfg.YANGDirs}
	if v := gottpVersion(); v != develVersion {
		opts.Version = v
	}
	if cfg.AllowWrite {
		opts.Write = func(root string, files []parser.File) error {
			return replaceFiles(root, files, false)
		}
		opts.Lock = func(root string) (func(), error) {
			l, err := lockLibrary(root, "mcp save_parser")
			var held *lockHeldError
			if errors.As(err, &held) {
				return nil, &mcpserver.LockHeldError{Err: err}
			}
			if err != nil {
				return nil, err
			}
			// A lock it can't remove is reported, with the way to
			// clear it, by the next writer.
			return func() { l.release() }, nil
		}
	}
	if cfg.Anonymize {
		id, err := libraryIDOf(cfg.Library)
		if err != nil {
			return nil, err
		}
		cfgDir, err := configRoot()
		if err != nil {
			return nil, err
		}
		key, err := readKey(cfgDir, id)
		if err != nil {
			return nil, err
		}
		opts.AnonymizeKey = key
	}
	srv, err := mcpserver.New(opts)
	if err != nil {
		return nil, broken("%v", err)
	}
	return srv, nil
}

func runMCP(ctx context.Context, e *env, args []string) error {
	fl := e.flags()
	libFlag := libraryFlag(fl)
	allowWrite := fl.Bool("allow-write", false, "offer save_parser, which writes a parser's template, schema and manifest fields (never samples, approved outputs or guard.yaml); not with --anonymize")
	anonymize := fl.Bool("anonymize", false, "build every response from a self-checked anonymized copy of the library, made in memory with the library's anonymizer key (which must exist); not with --allow-write")
	yangFlag := yangDirFlag(fl)
	if _, err := e.parse(fl, args, 0); err != nil {
		return err
	}
	yangDir, err := e.yangDir(yangFlag)
	if err != nil {
		return err
	}
	if e.format != "text" {
		return broken("gottp mcp has no --format: it speaks MCP on stdout")
	}
	root, err := e.findLibrary(*libFlag)
	if err != nil {
		return err
	}
	srv, err := NewMCPServer(MCPConfig{Library: root, AllowWrite: *allowWrite, Anonymize: *anonymize, Now: e.inv.Now, YANGDirs: yangDir})
	if err != nil {
		return err
	}
	// stdout is the protocol: everything else goes to stderr.
	fmt.Fprintf(e.inv.Stderr, "gottp mcp: serving library %s over stdio (save_parser %s, anonymize %s)\n", root, onOff(*allowWrite), onOff(*anonymize))
	t := &mcp.IOTransport{Reader: io.NopCloser(e.inv.Stdin), Writer: nopWriteCloser{e.inv.Stdout}}
	if err := srv.Run(ctx, t); err != nil && ctx.Err() == nil {
		return broken("%v", err)
	}
	return nil
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }
