package config

import (
	"fmt"
	"strings"

	"fbx/pkg/provisioner"
	"fbx/pkg/provisioner/bash"
	"fbx/pkg/provisioner/script"
	"fbx/pkg/provisioner/transfer"
)

type ProvisionerStep struct {
	Name     string           `yaml:"name"`
	Become   bool             `yaml:"become,omitempty"`
	Bash     *bash.Config     `yaml:"bash,omitempty"`
	Script   *script.Config   `yaml:"script,omitempty"`
	Cp       *transfer.Config `yaml:"cp,omitempty"`
	Download *transfer.Config `yaml:"download,omitempty"`
}

func (s ProvisionerStep) New(options provisioner.Options) (provisioner.Provisioner, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	options.Become = s.Become
	switch {
	case s.Bash != nil:
		return bash.New(*s.Bash, options)
	case s.Script != nil:
		return script.New(*s.Script, options)
	case s.Cp != nil:
		return transfer.New(*s.Cp, options, false)
	default:
		return transfer.New(*s.Download, options, true)
	}
}

func (s ProvisionerStep) Validate() error {
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("name is required")
	}
	types := 0
	for _, present := range []bool{s.Bash != nil, s.Script != nil, s.Cp != nil, s.Download != nil} {
		if present {
			types++
		}
	}
	if types != 1 {
		return fmt.Errorf("specify exactly one of bash, script, cp, or download")
	}
	switch {
	case s.Bash != nil:
		return s.Bash.Validate()
	case s.Script != nil:
		return s.Script.Validate()
	case s.Become:
		return fmt.Errorf("become is unsupported for file transfers")
	case s.Cp != nil:
		return s.Cp.Validate()
	default:
		return s.Download.Validate()
	}
}
