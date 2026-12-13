package plugins

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	worknet "patrol/features/work-net"
	"patrol/internal/checks"
	"patrol/internal/features"
)

func TestPluginsValidate(t *testing.T) {
	t.Parallel()

	ok := Marketplace{Name: "acme-1.x", URL: "git@git.example:acme/market.git", Ref: "main"}

	for name, tc := range map[string]struct {
		list    []Marketplace
		wantErr bool
	}{
		"valid":          {[]Marketplace{ok}, false},
		"empty ref":      {[]Marketplace{{Name: "a", URL: "https://x.example/a.git"}}, false},
		"empty list":     {nil, false},
		"empty name":     {[]Marketplace{{URL: ok.URL}}, true},
		"bad name":       {[]Marketplace{{Name: "../a", URL: ok.URL}}, true},
		"dot name":       {[]Marketplace{{Name: ".a", URL: ok.URL}}, true},
		"empty url":      {[]Marketplace{{Name: "a"}}, true},
		"url with hash":  {[]Marketplace{{Name: "a", URL: ok.URL + "#v1"}}, true},
		"url with dash":  {[]Marketplace{{Name: "a", URL: "--upload-pack=x"}}, true},
		"url with space": {[]Marketplace{{Name: "a", URL: "https://x.example/a b.git"}}, true},
		"ref with hash":  {[]Marketplace{{Name: "a", URL: ok.URL, Ref: "v#1"}}, true},
		"ref with dash":  {[]Marketplace{{Name: "a", URL: ok.URL, Ref: "-x"}}, true},
		"ref with space": {[]Marketplace{{Name: "a", URL: ok.URL, Ref: "a b"}}, true},
		"duplicate name": {[]Marketplace{ok, ok}, true},
	} {
		err := (&Config{Marketplaces: tc.list}).Validate()

		if (err != nil) != tc.wantErr || err != nil && !errors.Is(err, ErrConfig) {
			t.Errorf("%s: got %v, want error %v", name, err, tc.wantErr)
		}
	}
}

func TestMarketplaceHost(t *testing.T) {
	t.Parallel()

	for src, want := range map[string]string{
		"git@h:g/r.git":            "h",
		"ssh://git@h:2222/g/r.git": "h",
		"https://h/g/r.git":        "h",
		"/srv/git/r.git":           "",
		"./r.git":                  "",
		"file:///srv/r.git":        "",
	} {
		if got := marketplaceHost(src); got != want {
			t.Errorf("marketplaceHost(%q) = %q, want %q", src, got, want)
		}
	}
}

func TestWithChecks(t *testing.T) {
	t.Parallel()

	cs := checks.Config{
		"work-net": {Type: checks.TypeTCP, Target: "h:22"},
		"other":    {Type: checks.TypeTCP, Target: "elsewhere:22"},
		"web":      {Type: checks.TypeHTTP, Target: "https://h/"},
	}
	at := func(url string) *Config { return &Config{Marketplaces: []Marketplace{{Name: "m", URL: url}}} }

	man, err := features.NewManifest(features.Set{Name: Row(), "tasks": {}, "os": {}, "net": {}, "work-net": worknet.Row()}, nil)
	if err != nil {
		t.Fatal(err)
	}

	in := man.Builtin()

	got := WithChecks(in, at("git@h:g/r.git"), cs)[Name]
	if len(got.Live) != 0 || !slices.Equal(got.Needs, []string{"os", "net", "work-net"}) {
		t.Errorf("plugins %+v, want work-net as a need and no live check", got)
	}

	got = WithChecks(in, at("git@elsewhere2:g/r.git"), cs)[Name]
	if len(got.Live) != 0 || !slices.Equal(got.Needs, []string{"os", "net"}) {
		t.Errorf("plugins %+v with a marketplace on another host, want its needs and live as they were", got)
	}

	listed := maps.Clone(in)
	listed[Name] = features.Feature{Live: []string{"work-net"}}

	got = WithChecks(listed, at("https://H/g/r.git"), cs)[Name]
	if !slices.Equal(got.Live, []string{"work-net"}) || len(got.Needs) != 0 {
		t.Errorf("plugins %+v with work-net listed, want it once and no need", got)
	}

	out := WithChecks(in, at("git@h:g/r.git"), cs)

	if !slices.Equal(in[Name].Needs, []string{"os", "net"}) || !reflect.DeepEqual(out["tasks"], in["tasks"]) {
		t.Error("the given features changed, or another feature did")
	}

	cs["mirror"] = checks.Check{Type: checks.TypeTCP, Target: "h:443"}

	if got = WithChecks(in, at("git@h:g/r.git"), cs)[Name]; !slices.Equal(got.Live, []string{"mirror"}) {
		t.Errorf("plugins live %v, want the unowned mirror check alone", got.Live)
	}
}
