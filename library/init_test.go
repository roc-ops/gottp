package library_test

import (
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/roc-ops/gottp/library"
)

func TestInit(t *testing.T) {
	opts := library.InitOptions{Name: "my parsers", Description: "Invented: core.example.net", ID: "0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10"}
	files, err := library.Init(opts)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if len(files) != 1 || files[0].Path != "library.yaml" {
		t.Fatalf("files: %+v", files)
	}
	want := "description: 'Invented: core.example.net'\nformat_version: 1\nid: 0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10\nname: my parsers\n"
	if string(files[0].Data) != want {
		t.Fatalf("library.yaml:\n%s\nwant:\n%s", files[0].Data, want)
	}
	again, _ := library.Init(opts)
	if string(again[0].Data) != string(files[0].Data) {
		t.Fatal("Init is not deterministic")
	}
	lib, err := library.Load(fstest.MapFS{"library.yaml": {Data: files[0].Data}})
	if err != nil {
		t.Fatalf("Load of a new library: %v", err)
	}
	if lib.Config.Name != opts.Name || lib.Config.ID != opts.ID || lib.Config.Description != opts.Description {
		t.Fatalf("round trip: %+v", lib.Config)
	}
}

func TestInitRejects(t *testing.T) {
	for name, opts := range map[string]library.InitOptions{
		"no name":  {ID: "0b9f6a1c-3d2e-4f50-8a7b-6c5d4e3f2a10"},
		"no id":    {Name: "x"},
		"bad id":   {Name: "x", ID: "not-a-uuid"},
		"upper id": {Name: "x", ID: "0B9F6A1C-3D2E-4F50-8A7B-6C5D4E3F2A10"},
	} {
		if _, err := library.Init(opts); err == nil {
			t.Errorf("%s: Init accepted %+v", name, opts)
		}
	}
}

func TestNewID(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	a, err := library.NewID()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := library.NewID()
	if !re.MatchString(a) || !re.MatchString(b) || a == b {
		t.Fatalf("NewID gave %q and %q", a, b)
	}
	if _, err := library.Init(library.InitOptions{Name: "x", ID: a}); err != nil {
		t.Fatalf("Init rejects a NewID id: %v", err)
	}
	if strings.ToLower(a) != a {
		t.Fatal("id not lowercase")
	}
}
