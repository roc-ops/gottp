package library

import (
	"io/fs"
	"strings"
)

// Info summarises a library: what `gottp info` prints. Fields are declared
// in sorted order so its JSON has sorted keys.
type Info struct {
	Digest        string         `json:"digest"`
	FormatVersion int            `json:"format_version"`
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Parsers       int            `json:"parsers"`
	Platforms     []PlatformInfo `json:"platforms"`
}

// PlatformInfo counts one platform's parsers.
type PlatformInfo struct {
	DisplayName      string        `json:"display_name,omitempty"`
	Parsers          int           `json:"parsers"`
	Path             string        `json:"path"`
	Platform         string        `json:"platform"`
	SoftwareVersions []VersionInfo `json:"software_versions"`
}

// VersionInfo counts one software version folder's parsers.
// SoftwareVersion is empty for a folder with no parsers.
type VersionInfo struct {
	Parsers         int    `json:"parsers"`
	Path            string `json:"path"`
	SoftwareVersion string `json:"software_version,omitempty"`
}

// ReadInfo loads the library at the root of fsys and summarises it. It
// returns Load's error for a broken library.
func ReadInfo(fsys fs.FS) (*Info, error) {
	lib, err := Load(fsys)
	if err != nil {
		return nil, err
	}
	digest, err := Digest(fsys)
	if err != nil {
		return nil, err
	}
	info := &Info{
		Digest:        digest,
		FormatVersion: lib.Config.FormatVersion,
		ID:            lib.Config.ID,
		Name:          lib.Config.Name,
		Parsers:       len(lib.Parsers),
		Platforms:     []PlatformInfo{},
	}
	for _, plat := range lib.Platforms {
		pi := PlatformInfo{
			DisplayName:      plat.Config.DisplayName,
			Path:             plat.Dir,
			Platform:         plat.Config.Platform,
			SoftwareVersions: []VersionInfo{},
		}
		for _, v := range plat.Versions {
			vi := VersionInfo{Path: v}
			for _, p := range lib.Parsers {
				if strings.HasPrefix(p.Dir, v+"/") {
					vi.Parsers++
					vi.SoftwareVersion = p.Manifest.SoftwareVersion
				}
			}
			pi.Parsers += vi.Parsers
			pi.SoftwareVersions = append(pi.SoftwareVersions, vi)
		}
		info.Platforms = append(info.Platforms, pi)
	}
	return info, nil
}
