package compose

import "testing"

// A value under a tag errata does not know is not literal, at its line,
// with the text compose-go reads; one under !!str, and one under !override,
// which compose-go reads as written, read literal, and a !reset drops the
// value the base file gives. Planted breaks: produced without tagged;
// the walk handed no composeTags.
func TestUnknownTagIsNotLiteral(t *testing.T) {
	files := map[string]string{
		"compose.yaml":  "services:\n  web:\n    image: !Ref nginx\n    container_name: !!str web\n    environment:\n      A: !ENV x\n    ports: [!Ref '80:80']\n    hostname: base\n    user: root\n",
		"override.yaml": "services:\n  web:\n    hostname: !override h\n    user: !reset null\n",
	}
	for key, want := range map[string]string{
		"image":          "image=nginx@compose.yaml:3!",
		"container_name": "container_name=web@compose.yaml:4",
		"environment.A":  "environment.A=x@compose.yaml:6!",
		"hostname":       "hostname=h@override.yaml:3",
	} {
		got, err := read(t, files, Spec{Overrides: []string{"override.yaml"}, Service: "web", Key: key})
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", key, got, err, want)
		}
	}
	if got, err := read(t, files, Spec{Service: "web", Key: "ports.0.target"}); err != nil || got != "ports.0.target=80:80@compose.yaml:7!" {
		t.Errorf("ports: got %q, %v", got, err)
	}
	if got, err := read(t, files, Spec{Overrides: []string{"override.yaml"}, Service: "web", Key: "user"}); err != nil || got != "" {
		t.Errorf("user after !reset: got %q, %v", got, err)
	}
}

// A value below a sequence under a tag errata does not know, such as !If,
// is not literal, at its line; one below !override, which compose-go reads
// as written, a sequence too, reads literal, and a tag errata does not
// know below !override still marks. Planted break: the walk handed no
// composeTags.
func TestTaggedCollectionIsNotLiteral(t *testing.T) {
	files := map[string]string{
		"compose.yaml":  "services:\n  web:\n    image: nginx\n    dns: !If [1.1.1.1, 8.8.8.8]\n    ports: ['80:80']\n    cap_add: [A]\n",
		"override.yaml": "services:\n  web:\n    ports: !override ['81:81']\n    cap_add: !override [!Ref B]\n",
	}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Service: "web", Key: "dns.1"}, "dns.1=8.8.8.8@compose.yaml:4!"},
		{Spec{Overrides: []string{"override.yaml"}, Service: "web", Key: "ports.0.target"}, "ports.0.target=81@override.yaml:3"},
		{Spec{Overrides: []string{"override.yaml"}, Service: "web", Key: "cap_add.0"}, "cap_add.0=B@override.yaml:4!"},
	} {
		if got, err := read(t, files, c.s); err != nil || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.s.Key, got, err, c.want)
		}
	}
}
