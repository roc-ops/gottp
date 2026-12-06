package library

import (
	"fmt"
	"sort"
	"strings"
)

// CommandInfo describes one command folder of a library arranged by command
// (ADR 0005), as a front end shows it: its numbered templates and schema
// revisions, which software versions use each, and its samples by software
// version. It is read from what the library loaded; it decides nothing.
// Fields are declared in sorted order so its JSON has sorted keys.
type CommandInfo struct {
	// Command is a single-command parser's command; Name and Inputs a
	// multi-input parser's, in its place.
	Command     string `json:"command,omitempty"`
	CommandStem string `json:"command_stem"`
	// Dir is the command folder, "<platform>/commands/<command_stem>".
	Dir    string            `json:"dir"`
	Inputs map[string]string `json:"inputs,omitempty"`
	Name   string            `json:"name,omitempty"`
	// Platform is the platform folder.
	Platform  string         `json:"platform"`
	Revisions []RevisionInfo `json:"revisions"`
	Templates []TemplateInfo `json:"templates"`
	// Versions are the software versions that have samples of the command
	// or whose list names it, in natural order.
	Versions []CommandVersionInfo `json:"versions"`
}

// TemplateInfo is one numbered template of a command.
type TemplateInfo struct {
	// Accepted is when a person approved the template (provenance), empty
	// when none has.
	Accepted string `json:"accepted,omitempty"`
	// Generator is how it was made (provenance): human, heuristic, model
	// or hybrid.
	Generator    string `json:"generator"`
	GottpVersion string `json:"gottp_version,omitempty"`
	HumanEdited  bool   `json:"human_edited,omitempty"`
	Number       int    `json:"number"`
	// Path is templates/<n>.ttp, library-relative.
	Path string `json:"path"`
	// Ref is the template's address, "<platform>/commands/<command_stem>/
	// templates/<n>" (TemplateRef).
	Ref string `json:"ref"`
	// Schema is the revision the template fills; 0 for none.
	Schema int `json:"schema,omitempty"`
	// Users are the parsers whose version list names the template (Users).
	Users []string `json:"users"`
}

// RevisionInfo is one numbered schema revision of a command.
type RevisionInfo struct {
	Number int    `json:"number"`
	Path   string `json:"path"`
	// Published is the revision's publication record in schema.yaml; nil
	// for a draft.
	Published *Publication `json:"published,omitempty"`
	// Users are the parsers whose version list names the revision
	// (RevisionUsers).
	Users []string `json:"users"`
}

// CommandVersionInfo is one software version of a command: the template
// and revision its list names, and its samples.
type CommandVersionInfo struct {
	// Folder is the software version folder (the cleaned form).
	Folder string `json:"folder"`
	// Parser is the parser's id, "<platform>/<software_version>/
	// <command_stem>", when the version's list names the command; empty
	// otherwise (a load error when it has samples).
	Parser  string              `json:"parser,omitempty"`
	Samples []CommandSampleInfo `json:"samples"`
	Schema  int                 `json:"schema,omitempty"`
	// SoftwareVersion is the raw software version: the list's, else the
	// first sample's.
	SoftwareVersion string `json:"software_version"`
	Template        int    `json:"template,omitempty"`
}

// CommandSampleInfo is one sample's metadata in command.yaml.
type CommandSampleInfo struct {
	Hardware string `json:"hardware,omitempty"`
	Name     string `json:"name"`
	// SoftwareVersion is the raw software version, and VersionSource how
	// it is known (asserted, evidence, unknown or input).
	SoftwareVersion string `json:"software_version"`
	VersionEvidence string `json:"version_evidence,omitempty"`
	VersionInput    string `json:"version_input,omitempty"`
	VersionSource   string `json:"version_source"`
}

// VersionListInfo is one software version's list
// (<platform>/versions/<software_version>.yaml).
type VersionListInfo struct {
	BasedOn  string                    `json:"based_on,omitempty"`
	Commands map[string]VersionCommand `json:"commands"`
	// Folder is the software version folder (the file's name).
	Folder   string `json:"folder"`
	Path     string `json:"path"`
	Platform string `json:"platform"`
	// SoftwareVersion is the raw software version.
	SoftwareVersion string `json:"software_version"`
}

// Commands describes every command folder the library has, sorted by
// platform, then command folder. A command whose own files don't load is
// listed with what could be read.
func (l *Library) Commands() []CommandInfo {
	if l == nil || l.asm == nil {
		return nil
	}
	a := l.asm
	keys := sortedNames(a.commands)
	out := make([]CommandInfo, 0, len(keys))
	for _, k := range keys {
		c := a.commands[k]
		ci := CommandInfo{CommandStem: c.stem, Dir: c.dir, Platform: c.platform, Templates: []TemplateInfo{}, Revisions: []RevisionInfo{}, Versions: []CommandVersionInfo{}}
		if c.cfg != nil {
			ci.Command, ci.Name = c.cfg.Command, c.cfg.Name
			if c.cfg.Inputs != nil {
				ci.Inputs = map[string]string{}
				for n, cmd := range c.cfg.Inputs {
					ci.Inputs[n] = cmd
				}
			}
		}
		for _, n := range sortedNumbers(c.templateFiles) {
			r := TemplateRef{Platform: c.platform, CommandStem: c.stem, Number: n}
			ti := TemplateInfo{Number: n, Path: r.Path(), Ref: r.String(), Users: nonNil(l.Users(r))}
			if c.templates != nil {
				if e, ok := c.templates.Templates[n]; ok {
					pv := e.Provenance
					ti.Accepted, ti.Generator, ti.GottpVersion, ti.HumanEdited, ti.Schema = pv.Accepted, pv.Generator, pv.GottpVersion, pv.HumanEdited, e.Schema
				}
			}
			ci.Templates = append(ci.Templates, ti)
		}
		for _, n := range sortedNumbers(c.schemaFiles) {
			ri := RevisionInfo{Number: n, Path: fmt.Sprintf("%s/%s/%d.yang", c.dir, SchemaDir, n), Users: nonNil(l.RevisionUsers(c.platform, c.stem, n))}
			if c.revisions != nil {
				if p, ok := c.revisions.Revisions[n]; ok {
					pub := p
					ri.Published = &pub
				}
			}
			ci.Revisions = append(ci.Revisions, ri)
		}
		folders := map[string]bool{}
		for f := range c.sampleDirs {
			folders[f] = true
		}
		if c.cfg != nil {
			for f := range c.cfg.Samples {
				folders[f] = true
			}
		}
		for lk, lf := range a.lists {
			if strings.HasPrefix(lk, c.platform+"/") {
				if _, ok := lf.list.Commands[c.stem]; ok {
					folders[lf.folder] = true
				}
			}
		}
		names := sortedNames(folders)
		sort.SliceStable(names, func(i, j int) bool { return naturalLess(names[i], names[j]) })
		for _, f := range names {
			v := CommandVersionInfo{Folder: f, Samples: []CommandSampleInfo{}}
			if lf := a.lists[c.platform+"/"+f]; lf != nil {
				v.SoftwareVersion = lf.list.SoftwareVersion
				if vc, ok := lf.list.Commands[c.stem]; ok {
					v.Parser = c.platform + "/" + f + "/" + c.stem
					v.Template, v.Schema = vc.Template, vc.Schema
				}
			}
			if c.cfg != nil {
				samples := c.cfg.Samples[f]
				for _, name := range sortedNames(samples) {
					m := samples[name]
					v.Samples = append(v.Samples, CommandSampleInfo{
						Hardware: m.Hardware, Name: name, SoftwareVersion: m.SoftwareVersion,
						VersionEvidence: m.VersionEvidence, VersionInput: m.VersionInput, VersionSource: m.VersionSource,
					})
					if v.SoftwareVersion == "" {
						v.SoftwareVersion = m.SoftwareVersion
					}
				}
			}
			if v.SoftwareVersion == "" {
				v.SoftwareVersion = f
			}
			ci.Versions = append(ci.Versions, v)
		}
		out = append(out, ci)
	}
	return out
}

// VersionLists describes every version list the library loaded, sorted by
// platform, then software version in natural order.
func (l *Library) VersionLists() []VersionListInfo {
	if l == nil || l.asm == nil {
		return nil
	}
	out := make([]VersionListInfo, 0, len(l.asm.lists))
	for _, lf := range l.asm.lists {
		v := VersionListInfo{BasedOn: lf.list.BasedOn, Commands: map[string]VersionCommand{}, Folder: lf.folder, Path: lf.path, Platform: lf.platform, SoftwareVersion: lf.list.SoftwareVersion}
		for stem, vc := range lf.list.Commands {
			v.Commands[stem] = vc
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Platform != out[j].Platform {
			return out[i].Platform < out[j].Platform
		}
		return naturalLess(out[i].Folder, out[j].Folder)
	})
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
