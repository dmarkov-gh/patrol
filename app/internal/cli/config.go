package cli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/app"
	"patrol/internal/config"
	"patrol/internal/paths"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/web"
)

// ConfigCmd is `patrol config`.
type ConfigCmd struct {
	Show    ConfigShow    `cmd:"" help:"prints every value in effect grouped by feature, each marked as set in config.yml, set to its default, or the default; FEATURE shows one feature"`
	Migrate ConfigMigrate `cmd:"" help:"proposes config.yml with every key that moved written at its new path, for the user to apply; prints nothing to do when none moved"`
	Check   ConfigCheck   `cmd:"" help:"loads config.yml, or FILE, as this build would start with it, strictly and without side effects; exit 1 with the parser's message when it refuses; a gate whose needs lack its folder's profile is printed as a warning and does not refuse"`
}

// ConfigCheck is `config check`.
type ConfigCheck struct {
	File string `short:"f" placeholder:"FILE" help:"the document to check instead of the config; a session gives a file inside _work/"`
}

// ConfigMigrate is `config migrate`.
type ConfigMigrate struct{}

// ConfigShow is `config show`.
type ConfigShow struct {
	Feature string `arg:"" optional:"" help:"the feature to show; empty shows all"`
	JSON    bool   `name:"json" help:"prints the values with their defaults, descriptions and stores as JSON"`
	Stdin   bool   `name:"stdin" help:"reads the document from stdin instead of the config"`
}

// Run prints the values by feature.
func (c *ConfigShow) Run(k *Ctx) error {
	y, err := c.load(k)
	if err != nil {
		return err
	}

	v, err := app.ConfigViewOf(y)
	if err != nil {
		return err
	}

	if c.JSON {
		return c.printJSON(v)
	}

	for _, sec := range v.Sections {
		if c.Feature != "" && sec.Name != c.Feature {
			continue
		}

		fmt.Println(sec.Name + ":")

		for i := range sec.Rows {
			r := &sec.Rows[i]
			fmt.Printf("  %s = %s  [%s]\n", r.Key, r.Value, source(r))
		}
	}

	return nil
}

func (c *ConfigShow) load(k *Ctx) (*config.YAML, error) {
	if !c.Stdin {
		return k.Parser()
	}

	data, err := io.ReadAll(io.LimitReader(os.Stdin, proposal.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("config show: %w", err)
	}

	if len(data) > proposal.MaxBytes {
		return nil, proposal.ErrBig
	}

	return config.Bytes(data)
}

func (c *ConfigShow) printJSON(v *web.ConfigView) error {
	if c.Feature != "" {
		v.Sections = slices.DeleteFunc(v.Sections, func(s web.ConfigSection) bool { return s.Name != c.Feature })
	}

	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		return fmt.Errorf("config show: %w", err)
	}

	return nil
}

// source says where a row's value comes from.
func source(r *web.ConfigRow) string {
	switch {
	case !r.Set:
		return "default"
	case r.Default:
		return "config.yml, equal to the default"
	}

	return "config.yml"
}

// Run loads the config and reads every section of it.
func (c *ConfigCheck) Run(k *Ctx) error {
	y, err := c.load(k)
	if err != nil {
		return err
	}

	if cerr := app.Check(y); cerr != nil {
		return cerr
	}

	warns, err := app.Warnings(y)
	if err != nil {
		return err
	}

	for _, w := range warns {
		fmt.Println(w)
	}

	return nil
}

func (c *ConfigCheck) load(k *Ctx) (*config.YAML, error) {
	if c.File == "" {
		return k.Parser()
	}

	data, err := c.read(k)
	if err != nil {
		return nil, err
	}

	return config.Bytes(data)
}

func (c *ConfigCheck) read(k *Ctx) ([]byte, error) {
	if k.caller().session != "" {
		return readWorkFile(filepath.Join(k.Root, paths.WorkDir), c.File, "config file")
	}

	data, err := os.ReadFile(c.File)
	if err != nil {
		return nil, fmt.Errorf("config check: %w", err)
	}

	return data, nil
}

// Run stores the migrated config.yml as a proposal; it opens no app, which a moved key keeps from loading.
func (*ConfigMigrate) Run(k *Ctx) error {
	data, err := os.ReadFile(filepath.Join(k.Root, config.FileName))
	if err != nil {
		return fmt.Errorf("config migrate: %w", err)
	}

	out, done, err := config.Migrate(data, config.Moved())
	if err != nil {
		return err
	}

	if len(done) == 0 {
		fmt.Println("no key moved")

		return nil
	}

	pp, err := paths.New(paths.Root(k.Root), paths.DefaultConfig())
	if err != nil {
		return fmt.Errorf("config migrate: %w", err)
	}

	db, err := store.OpenUnmigrated(pp)
	if err != nil {
		return fmt.Errorf("config migrate: %w", err)
	}

	defer func() { _ = db.Close() }()

	author := cmp.Or(os.Getenv(session.Env), userSender)
	d := &proposal.Draft{
		Author: author, Target: proposal.Plain, Root: k.Root, Path: proposal.ConfigFile, Data: out, Direct: true,
		Why: "move " + strings.Join(done, ", "),
	}

	p, err := proposal.New(db).Add(k.Context, d)
	if err != nil {
		return err
	}

	fmt.Println(storedLine(p))

	return nil
}
