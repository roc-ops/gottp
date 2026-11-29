package parser

import (
	"reflect"
	"strings"
	"testing"
)

func TestTTPTagAliasesMatchLongNames(t *testing.T) {
	long := `<template>
<vars name="facts">source = "test"</vars>
<input load="text">i a</input>
<group name="outer">
i {{ n }}
  <group name="inner">value &lt; {{ value }}</group>
</group>
<output format="json"/>
</template>`
	want, err := ParseTemplate(long)
	if err != nil {
		t.Fatal(err)
	}
	for _, tags := range [][4]string{{"v", "i", "g", "o"}, {"v", "in", "grp", "out"}} {
		t.Run(strings.Join(tags[:], "-"), func(t *testing.T) {
			short := strings.NewReplacer(
				"<vars ", "<"+tags[0]+" ", "</vars>", "</"+tags[0]+">",
				"<input ", "<"+tags[1]+" ", "</input>", "</"+tags[1]+">",
				"<group ", "<"+tags[2]+" ", "</group>", "</"+tags[2]+">",
				"<output ", "<"+tags[3]+" ",
			).Replace(long)
			got, err := ParseTemplate(short)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("short and long forms differ:\nshort: %#v\nlong:  %#v", got, want)
			}
		})
	}
}

func TestTTPTagAliasesRequireTagBoundaries(t *testing.T) {
	text := "<group>before <outlier> <inside> <value> <![CDATA[<o>]]> after</group>"
	tmpl, err := ParseTemplate(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpl.Groups) != 1 || tmpl.Groups[0].Pattern != "before <outlier> <inside> <value> <o> after" {
		t.Fatalf("expected literal group content, got %#v", tmpl.Groups)
	}
}
