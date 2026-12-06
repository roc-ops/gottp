package library

import (
	_ "embed"
	"fmt"
	"regexp"

	"github.com/roc-ops/gottp/internal/strictyaml"
)

// FormatVersion is the library folder format this gottp reads and writes. It
// names the folder format only; a library's version identity is its digest.
const FormatVersion = 1

// DefaultNamespaceBase is the schema namespace base when neither library.yaml
// nor platform.yaml sets one.
const DefaultNamespaceBase = "urn:gottp:parser"

// File names at the library and platform levels.
const (
	LibraryFile  = "library.yaml"
	PlatformFile = "platform.yaml"
	GuardFile    = "guard.yaml"
)

// Config is library.yaml. Its fields are declared in sorted order so that
// the file Init writes has sorted keys.
type Config struct {
	Description   string `yaml:"description,omitempty"`
	FormatVersion int    `yaml:"format_version"`
	// ID is a random UUID written when the library is created. It ties the
	// library to its anonymizer key, which is kept outside the library.
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	// Schema holds library-wide defaults a platform may override.
	Schema *SchemaDefaults `yaml:"schema,omitempty"`
}

// SchemaDefaults is the schema: block of library.yaml and platform.yaml.
type SchemaDefaults struct {
	// NamespaceBase is the base of schema namespaces, such as
	// "urn:gottp:parser". Required when a schema: block is present.
	NamespaceBase string `yaml:"namespace_base"`
}

// PlatformConfig is a platform's platform.yaml.
type PlatformConfig struct {
	DisplayName string `yaml:"display_name,omitempty"`
	// Platform is the exact string every manifest under the platform must
	// hold; the platform folder is its cleaned form.
	Platform string          `yaml:"platform"`
	Schema   *SchemaDefaults `yaml:"schema,omitempty"`
}

// NamespaceBase returns the library's schema namespace base, or
// DefaultNamespaceBase.
func (c Config) NamespaceBase() string {
	if c.Schema != nil && c.Schema.NamespaceBase != "" {
		return c.Schema.NamespaceBase
	}
	return DefaultNamespaceBase
}

var (
	uuidRe     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	noSpaceRe  = regexp.MustCompile(`^\S+$`)
	hasAlnumRe = regexp.MustCompile(`[A-Za-z0-9]`)
)

// ParseConfig strictly decodes library.yaml.
func ParseConfig(data []byte) (*Config, error) {
	var c Config
	if err := strictyaml.Decode(data, &c); err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) validate() error {
	if c.FormatVersion != FormatVersion {
		return fmt.Errorf("format_version %d is missing or unsupported (this gottp reads %d)", c.FormatVersion, FormatVersion)
	}
	if !uuidRe.MatchString(c.ID) {
		return fmt.Errorf("id %q is missing or not a lowercase UUID", c.ID)
	}
	if c.Name == "" {
		return fmt.Errorf("name is missing")
	}
	return c.Schema.validate()
}

func (s *SchemaDefaults) validate() error {
	if s == nil {
		return nil
	}
	if !noSpaceRe.MatchString(s.NamespaceBase) {
		return fmt.Errorf("schema.namespace_base %q is missing, empty or holds spaces", s.NamespaceBase)
	}
	return nil
}

// ParsePlatformConfig strictly decodes platform.yaml.
func ParsePlatformConfig(data []byte) (*PlatformConfig, error) {
	var p PlatformConfig
	if err := strictyaml.Decode(data, &p); err != nil {
		return nil, err
	}
	if p.Platform == "" {
		return nil, fmt.Errorf("platform is missing")
	}
	if !hasAlnumRe.MatchString(p.Platform) {
		return nil, fmt.Errorf("platform %q has no letter or digit, so it has no folder name", p.Platform)
	}
	if err := p.Schema.validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

//go:embed schemas/library.schema.json
var librarySchema []byte

//go:embed schemas/platform.schema.json
var platformSchema []byte

// LibrarySchema returns the published JSON Schema for library.yaml.
func LibrarySchema() []byte { return append([]byte(nil), librarySchema...) }

// PlatformSchema returns the published JSON Schema for platform.yaml.
func PlatformSchema() []byte { return append([]byte(nil), platformSchema...) }
