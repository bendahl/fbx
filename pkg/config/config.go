package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"go.yaml.in/yaml/v4"
)

var (
	nameRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	imageRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}:[a-z0-9][a-z0-9_.-]{0,47}$`)
	userRE   = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	bcryptRE = regexp.MustCompile(`^\$2[aby]\$(0[4-9]|[12][0-9]|3[01])\$[./A-Za-z0-9]{53}$`)
)

func Name(s string) bool      { return nameRE.MatchString(s) }
func ImageName(s string) bool { return imageRE.MatchString(s) }

type File struct {
	Network map[string]Network `yaml:"network"`
	Image   map[string]Image   `yaml:"image"`
	VM      map[string]VM      `yaml:"vm"`
}
type Network struct {
	CIDR string `yaml:"cidr"`
}
type Image struct {
	URL    string `yaml:"url"`
	Digest string `yaml:"digest"`
}
type VM struct {
	Image     string   `yaml:"image"`
	TaskFiles []string `yaml:"taskfiles" json:"-"`
	Network   string   `yaml:"network"`
	IP        string   `yaml:"ip"`
	CPU       int      `yaml:"cpu"`
	Mem       int      `yaml:"mem"`
	Disk      int64    `yaml:"disk"`
	User      string   `yaml:"user"`
	Password  string   `yaml:"password" json:"-"`
	SSHKey    string   `yaml:"ssh_pubkey"`
}

func (v *VM) Defaults() {
	if v.CPU == 0 {
		v.CPU = 2
	}
	if v.Mem == 0 {
		v.Mem = 512
	}
	if v.Network == "" {
		v.Network = "default"
	}
	if v.User == "" {
		v.User = "sandbox"
	}
}

func (v *VM) Validate() error {
	if !ImageName(v.Image) || !Name(v.Network) {
		return errors.New("expected an image name:tag and a valid network name")
	}
	if v.CPU < 1 || v.CPU > 32 || v.Mem < 128 || v.Mem > 1048576 || v.Disk < 0 || v.Disk > 16384 {
		return errors.New("invalid VM resources")
	}
	if !userRE.MatchString(v.User) || v.User == "root" {
		return errors.New("invalid non-root SSH username")
	}
	if v.Password != "" && !bcryptRE.MatchString(v.Password) {
		return errors.New("password must be a bcrypt hash")
	}
	return nil
}

func Load(path string, out any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s must contain one YAML document", path)
	}
	return nil
}
