package script

type Config struct {
	TargetDir string   `yaml:"target_dir,omitempty"`
	Cleanup   *bool    `yaml:"cleanup,omitempty"`
	Scripts   []string `yaml:"scripts"`
}
