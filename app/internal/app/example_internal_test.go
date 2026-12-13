package app

import (
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/config/configtest"
	"patrol/internal/features"
	"patrol/internal/patrol"
	"patrol/internal/repotest"
)

// commonKeys are the blocks every section takes, which an example may leave out.
var commonKeys = []string{"needs", "live", "ready", "power", "what", "icon", "allow", "jobs", "checks"}

// exampleKeys are the keys config.example.yml holds: every feature and under it the keys its declared section names.
func exampleKeys(tb testing.TB) []config.Key {
	tb.Helper()

	man, err := NewManifest()
	if err != nil {
		tb.Fatal(err)
	}

	names := slices.Sorted(maps.Keys(patrol.DefaultFeatures(man)))
	out := make([]config.Key, 0, len(names))

	for _, name := range names {
		sec := man.Section(name)
		if sec == nil {
			sec = new(struct {
				features.Common `yaml:",inline"`
			})
		}

		f := config.Section{Name: name, Type: reflect.TypeOf(sec).Elem()}.Key()
		f.Optional = true

		for i := range f.Keys {
			f.Keys[i].Optional = slices.Contains(commonKeys, f.Keys[i].Name)
			f.Optional = f.Optional && f.Keys[i].Optional
		}

		out = append(out, f)
	}

	return out
}

// TestExampleKeys: config.example.yml holds every key the declared sections read, each with its comment.
func TestExampleKeys(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	if err = configtest.CheckExampleKeys(data, exampleKeys(t)); err != nil {
		t.Error(err)
	}
}

// TestExampleDefaults: a scalar the example shows without "example" in its comment equals the code's default.
func TestExampleDefaults(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	var doc yaml.Node
	if err = yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}

	v, err := defaultView()
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{}

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			want[sec.Name+"."+r.Key] = r.Value
		}
	}

	var bad []string

	var walk func(path string, n *yaml.Node)

	walk = func(path string, n *yaml.Node) {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, val := n.Content[i], n.Content[i+1]
			p := strings.TrimPrefix(path+"."+k.Value, ".")
			def, ok := want[p]

			switch {
			case val.Kind == yaml.MappingNode:
				walk(p, val)
			case val.Kind != yaml.ScalarNode || !ok || strings.Contains(val.LineComment+k.LineComment, "example"):
			case !sameValue(val.Value, def):
				bad = append(bad, p+": example "+val.Value+", default "+def)
			}
		}
	}

	walk("", doc.Content[0])

	if len(bad) > 0 {
		t.Errorf("%s differs from the defaults:\n%s", config.ExampleName, strings.Join(bad, "\n"))
	}
}

// sameValue says a and b are one value: equal text ignoring case, or equal durations.
func sameValue(a, b string) bool {
	if home, err := os.UserHomeDir(); err == nil {
		a = strings.Replace(a, "~/", home+"/", 1)
	}

	if strings.EqualFold(a, b) {
		return true
	}

	da, aerr := time.ParseDuration(a)
	db, berr := time.ParseDuration(b)

	return aerr == nil && berr == nil && da == db
}
