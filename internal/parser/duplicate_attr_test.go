package parser

import (
	"strings"
	"testing"
)

// An attribute written twice on a tag fails the parse, as XML's "duplicate
// attribute" fails TTP's load (#782).
func TestDuplicateAttribute(t *testing.T) {
	const body = "interface {{ interface }}\n mtu {{ mtu }}\n"
	tests := []struct {
		name, template, want string
	}{
		{"group", "<group name=\"i*\" del=\"mtu\" del=\"speed\">\n" + body + "</group>", "<group> at line 1 has the attribute del= twice"},
		{"group name", "<group name=\"a*\" name=\"b*\">\n" + body + "</group>", "<group> at line 1 has the attribute name= twice"},
		{"nested group", "<group name=\"i\">\ninterface {{ i }}\n<group name=\"m\" method=\"table\" method=\"group\">\n mtu {{ mtu }}\n</group>\n</group>", "<group> at line 3 has the attribute method= twice"},
		{"template", "<template results=\"per_template\" results=\"per_input\">\n<group name=\"i\">\n" + body + "</group>\n</template>", "<template> at line 1 has the attribute results= twice"},
		{"vars", "<vars name=\"v\" name=\"w\">\nx = 1\n</vars>", "<vars> at line 1 has the attribute name= twice"},
		{"input", "<input name=\"a\" load=\"text\" load=\"python\">\nfoo\n</input>", "<input> at line 1 has the attribute load= twice"},
		{"output", "<output format=\"json\" format=\"yaml\"/>", "<output> at line 1 has the attribute format= twice"},
		{"macro", "<macro name=\"x\" name=\"y\">\ndef f(data):\n    return data\n</macro>", "<macro> at line 1 has the attribute name= twice"},
		{"lookup", "<lookup name=\"a\" name=\"b\" load=\"csv\">\nk,v\n1,2\n</lookup>", "<lookup> at line 1 has the attribute name= twice"},
		{"doc", "<doc name=\"a\" name=\"b\">\nhi\n</doc>", "<doc> at line 1 has the attribute name= twice"},
		{"namespaced", "<group name=\"i\" xmlns:p=\"urn:example:u\" p:a=\"1\" p:a=\"2\">\n" + body + "</group>", "<group> at line 1 has the attribute p:a= twice"},
		{"undeclared prefix", "<group name=\"i\" q:a=\"1\" q:a=\"2\">\n" + body + "</group>", "<group> at line 1 has the attribute q:a= twice"},
		{"extend", "<extend template=\"a\" template=\"b\"/>", "<extend> at line 1 has the attribute template= twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseTemplate(tt.template)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), `Python TTP fails to load this template: "duplicate attribute"`) {
				t.Errorf("error %v, want %q", err, tt.want)
			}
		})
	}
	// Different attributes, and the same attribute on two tags, are fine.
	if _, err := ParseTemplate("<group name=\"a\" del=\"mtu\">\n" + body + "</group>\n<group name=\"b\" del=\"mtu\">\n" + body + "</group>"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
