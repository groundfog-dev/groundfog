package transcode

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/types/descriptorpb"
)

func TestPathTemplate(t *testing.T) {
	cases := []struct {
		tmpl, path string
		ok         bool
		want       string // "field=value;..."
	}{
		{"/v1/{parent=projects/*/locations/*}/repositories", "/v1/projects/p/locations/us/repositories", true, "parent=projects/p/locations/us"},
		{"/v1/{name=projects/*/locations/*/repositories/*}", "/v1/projects/p/locations/us/repositories/r", true, "name=projects/p/locations/us/repositories/r"},
		{"/v1/{name=projects/*/locations/*/repositories/*}", "/v1/projects/p/locations/us/repositories/r/x", false, ""},
		{"/v1/{resource=projects/*/locations/*/repositories/*}:getIamPolicy", "/v1/projects/p/locations/l/repositories/r:getIamPolicy", true, "resource=projects/p/locations/l/repositories/r"},
		{"/v1/{name=projects/*/locations/*/repositories/*/dockerImages/*}", "/v1/projects/p/locations/l/repositories/r/dockerImages/a%252Fb@sha256:00", true, "name=projects/p/locations/l/repositories/r/dockerImages/a%2Fb@sha256:00"},
		{"/v1/{name=projects/*/locations/*/repositories/*/packages/*}", "/v1/projects/p/locations/l/repositories/r/packages/a%2Fb", true, "name=projects/p/locations/l/repositories/r/packages/a%2Fb"},
		{"/v1/{name=projects/*/locations/*/repositories/*/files/**}", "/v1/projects/p/locations/l/repositories/r/files/a/b/c", true, "name=projects/p/locations/l/repositories/r/files/a/b/c"},
		{"/v1/{repository.name=projects/*/locations/*/repositories/*}", "/v1/projects/p/locations/l/repositories/r", true, "repository.name=projects/p/locations/l/repositories/r"},
	}
	for _, c := range cases {
		tp, err := parseTemplate(c.tmpl)
		if err != nil {
			t.Fatal(err)
		}
		vars, ok := tp.match(c.path)
		if ok != c.ok {
			t.Errorf("%s ~ %s: ok = %v", c.tmpl, c.path, ok)
			continue
		}
		var got []string
		for _, v := range vars {
			got = append(got, v[0]+"="+v[1])
		}
		if ok && strings.Join(got, ";") != c.want {
			t.Errorf("%s ~ %s: vars = %v, want %s", c.tmpl, c.path, got, c.want)
		}
	}
}

// TestParseValueEnumNumber: an enum given by number parses as an int32, and
// one past the int32 range is an error rather than a number cut to 32 bits
// (4294967297 would become 1).
func TestParseValueEnumNumber(t *testing.T) {
	m := (&descriptorpb.FieldDescriptorProto{}).ProtoReflect()
	fd := m.Descriptor().Fields().ByName("type")
	if v, err := parseValue(m, fd, "TYPE_STRING"); err != nil || v.Enum() != 9 {
		t.Errorf("by name = %v, %v; want 9", v, err)
	}
	if v, err := parseValue(m, fd, "9"); err != nil || v.Enum() != 9 {
		t.Errorf("by number = %v, %v; want 9", v, err)
	}
	for _, s := range []string{"4294967297", "-2147483649", "nine"} {
		if v, err := parseValue(m, fd, s); err == nil {
			t.Errorf("parseValue(%q) = %v; want an error", s, v)
		}
	}
}
