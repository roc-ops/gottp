package comparison

import "testing"

// Text-body tags (<doc>, <macro>, <vars>/<variables>/<v>, <lookup>,
// <input>, <output>) end at their first real end tag, as Python TTP's
// XML parser ends them: an end tag inside a comment, CDATA section or
// processing instruction is text (#582). A comment or processing
// instruction in the body is dropped and a CDATA section is read as its
// text, so the tag's handler gets the body ElementTree gives.

// textBodyGroup is a group a text body hides from Python TTP when it
// holds a literal end tag in a comment or CDATA section.
const textBodyGroup = "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE }}\n</group>\n"

const textBodyData = "Gi0/0 is up\nGi0/1 is administratively down\n"

// TestTextBodyHidesGroup: a group between a literal end tag in a comment
// or CDATA section and the real end tag is the tag's text, not a group.
func TestTextBodyHidesGroup(t *testing.T) {
	tags := []struct{ name, open, close string }{
		{"doc", "<doc>", "</doc>"},
		{"macro", "<macro>", "</macro>"},
		{"vars", "<vars>", "</vars>"},
		{"variables", "<variables>", "</variables>"},
		{"v", "<v>", "</v>"},
		{"lookup", `<lookup name="l" load="python">`, "</lookup>"},
		{"input", `<input name="in1" load="text">`, "</input>"},
		{"output", "<output>", "</output>"},
	}
	for _, tag := range tags {
		forms := map[string]string{
			"comment": tag.open + "<!-- " + tag.close + "\n" + textBodyGroup + "x --> notes</" + tag.close[2:] + "\n" + textBodyGroup,
			"CDATA":   tag.open + "<![CDATA[ " + tag.close + "\n" + textBodyGroup + "]]> notes" + tag.close + "\n" + textBodyGroup,
		}
		for form, tmpl := range forms {
			t.Run(tag.name+"/"+form, func(t *testing.T) {
				RunComparison(t, "textbody_hides_group_"+tag.name+"_"+form, tmpl, textBodyData, nil, nil)
			})
		}
	}
}

// TestTextBodyContent: the text a tag's handler gets has its comments
// dropped and its CDATA sections read as text, so a literal end tag in a
// CDATA section is part of a macro's code, a variable's value, a lookup's
// table or an input's data.
func TestTextBodyContent(t *testing.T) {
	cases := []struct{ name, tmpl, data string }{
		{"macro_comment", "<macro>\n<!-- </macro> -->\ndef tag(data):\n    return data + \"!\"\n</macro>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") | macro(\"tag\") }} is {{ state | ORPHRASE }}\n</group>\n", textBodyData},
		{"macro_cdata", "<macro><![CDATA[\ndef tag(data):\n    return data + \"</macro>\"\n]]></macro>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") | macro(\"tag\") }} is {{ state | ORPHRASE }}\n</group>\n", textBodyData},
		// The cheap form: "</macro" with no '>' in a CDATA section, as
		// Python code would hold it.
		{"macro_cdata_cheap", "<macro><![CDATA[\ndef tag(data):\n    return data + \"</macro\" + \">\"\n]]></macro>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") | macro(\"tag\") }} is {{ state | ORPHRASE }}\n</group>\n", textBodyData},
		{"macro_split_by_comment", "<macro>\ndef tag(data):\n<!-- </macro> -->\n    return data + \"!\"\n</macro>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") | macro(\"tag\") }} is {{ state | ORPHRASE }}\n</group>\n", textBodyData},
		{"vars_comment", "<vars>\n<!-- </vars> -->\nsite = \"lab\"\n</vars>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE }}\n{{ site | set(site) }}\n</group>\n", textBodyData},
		{"vars_cdata", "<vars><![CDATA[\nsite = \"</vars>\"\n]]></vars>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE }}\n{{ site | set(site) }}\n</group>\n", textBodyData},
		{"lookup_comment", "<lookup name=\"states\" load=\"python\">\n<!-- </lookup> -->\n{\"up\": \"UP\"}\n</lookup>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE | lookup(\"states\", add_field=\"st\") }}\n</group>\n", textBodyData},
		{"lookup_cdata", "<lookup name=\"states\" load=\"python\"><![CDATA[\n{\"up\": \"</lookup>\"}\n]]></lookup>\n" +
			"<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") }} is {{ state | ORPHRASE | lookup(\"states\", add_field=\"st\") }}\n</group>\n", textBodyData},
		{"input_comment", "<input name=\"in1\" load=\"text\" groups=\"interfaces*\">\n<!-- </input> -->\nGi0/2 is up\n</input>\n" + textBodyGroup, textBodyData},
		{"input_cdata", "<input name=\"in1\" load=\"text\" groups=\"interfaces*\"><![CDATA[\nGi0/2 is </input>\n]]></input>\n" + textBodyGroup, textBodyData},
		{"output_comment", "<output>\n<!-- </output> -->\nformat = \"json\"\nreturner = \"self\"\n</output>\n" + textBodyGroup, textBodyData},
		{"output_cdata", "<output><![CDATA[\nformat = \"json\" # </output>\nreturner = \"self\"\n]]></output>\n" + textBodyGroup, textBodyData},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			RunComparison(t, "textbody_content_"+c.name, c.tmpl, c.data, nil, nil)
		})
	}
}

// TestTextBodyPI: a processing instruction (<?name ... ?>) in a text body
// is skipped like a comment, so a "</doc>" in it ends nothing, and
// dropped from the text the tag's handler gets (#586 review).
func TestTextBodyPI(t *testing.T) {
	groupLine := "<group name=\"interfaces*\">\n{{ name | re(\"Gi\\\\S+\") | macro(\"tag\") }} is {{ state | ORPHRASE }}\n{{ site | set(site) }}\n</group>\n"
	cases := []struct{ name, tmpl string }{
		{"doc_hides_group", "<doc>notes <?pi </doc> ?>\n" + textBodyGroup + "<?pi ?> x</doc>\n" + textBodyGroup},
		{"vars_hides_group", "<vars><?pi </vars>\n" + textBodyGroup + "?>\nsite = \"lab\"\n</vars>\n" + textBodyGroup},
		{"macro_hides_group", "<macro><?pi </macro>\n" + textBodyGroup + "?>\ndef tag(data):\n    return data + \"!\"\n</macro>\n" + textBodyGroup},
		{"v_hides_group", "<v><?pi </v>\n" + textBodyGroup + "?>\nsite = \"lab\"\n</v>\n" + textBodyGroup},
		{"lookup_hides_group", "<lookup name=\"l\" load=\"python\"><?pi </lookup>\n" + textBodyGroup + "?>\n{}\n</lookup>\n" + textBodyGroup},
		{"input_hides_group", "<input name=\"in1\" load=\"text\"><?pi </input>\n" + textBodyGroup + "?></input>\n" + textBodyGroup},
		{"output_hides_group", "<output><?pi </output>\n" + textBodyGroup + "?>\nreturner = \"self\"\n</output>\n" + textBodyGroup},
		{"doc_text", "<doc>a <?pi </doc> ?> b</doc>\n" + textBodyGroup},
		{"vars_value", "<vars>\nsite = \"a<?pi </vars> ?>b\"\n</vars>\n<macro>\ndef tag(data):\n    return data\n</macro>\n" + groupLine},
		{"macro_code", "<macro>\ndef tag(data):\n<?pi </macro> ?>\n    return data + \"<?x?>!\"\n</macro>\n<vars>\nsite = \"lab\"\n</vars>\n" + groupLine},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			RunComparison(t, "textbody_pi_"+c.name, c.tmpl, textBodyData, nil, nil)
		})
	}
}

// TestTextBodyInputNoData: an input's text with a comment or CDATA section
// holding "</input>", parsed with no outside data, as Python TTP parses it.
func TestTextBodyInputNoData(t *testing.T) {
	cases := map[string]string{
		"comment": "<input name=\"in1\" load=\"text\" groups=\"interfaces*\">\n<!-- </input> -->\nGi0/2 is up\n</input>\n" + textBodyGroup,
		"cdata":   "<input name=\"in1\" load=\"text\" groups=\"interfaces*\"><![CDATA[\nGi0/2 is </input>\n]]></input>\n" + textBodyGroup,
	}
	for name, tmpl := range cases {
		t.Run(name, func(t *testing.T) {
			RunComparison(t, "textbody_input_nodata_"+name, tmpl, "", nil, nil)
		})
	}
}
