package library_test

import (
	"encoding/json"
	"errors"
	"testing"

	"testing/fstest"

	"github.com/roc-ops/gottp/library"
	"github.com/roc-ops/gottp/parser"
)

func TestReadInfo(t *testing.T) {
	info, err := library.ReadInfo(goodLibrary())
	if err != nil {
		t.Fatalf("ReadInfo: %v", err)
	}
	got, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "digest": "` + digest(t, goodLibrary()) + `",
  "format_version": 1,
  "id": "5f0c6a8e-2b1d-4c3e-9a7f-1e2d3c4b5a69",
  "name": "example-parsers",
  "parsers": 4,
  "platforms": [
    {
      "display_name": "Example OS (invented)",
      "parsers": 3,
      "path": "example-os",
      "platform": "Example OS",
      "software_versions": [
        {
          "parsers": 2,
          "path": "example-os/1-2-3-a",
          "software_version": "1.2(3)A"
        },
        {
          "parsers": 1,
          "path": "example-os/unknown",
          "software_version": "unknown"
        }
      ]
    },
    {
      "parsers": 1,
      "path": "other-os",
      "platform": "Other-OS",
      "software_versions": [
        {
          "parsers": 1,
          "path": "other-os/9-0",
          "software_version": "9.0"
        }
      ]
    }
  ]
}`
	if string(got) != want {
		t.Fatalf("info JSON:\n%s\nwant:\n%s", got, want)
	}
}

func TestReadInfoEmptyVersionFolder(t *testing.T) {
	f := goodLibrary()
	f["other-os/versions/9-1.yaml"] = &fstest.MapFile{Data: []byte("software_version: \"9.1\"\n")}
	info, err := library.ReadInfo(f)
	if err != nil {
		t.Fatal(err)
	}
	vs := info.Platforms[1].SoftwareVersions
	if len(vs) != 2 || vs[1].Path != "other-os/9-1" || vs[1].Parsers != 0 || vs[1].SoftwareVersion != "" {
		t.Fatalf("empty version folder: %+v", vs)
	}
}

func TestReadInfoBrokenLibrary(t *testing.T) {
	f := goodLibrary()
	replaceIn(f, "library.yaml", "name:", "nmae:")
	_, err := library.ReadInfo(f)
	var le *parser.LoadError
	if !errors.As(err, &le) || le.Problems[0].Path != "library.yaml" {
		t.Fatalf("want a load error naming library.yaml, got %v", err)
	}
}
