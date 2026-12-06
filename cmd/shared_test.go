package cmd

import "testing"

func TestFlagsAfterVMName(t *testing.T) {
	fs := flags("vm start")
	cpu := fs.Int("cpu", 2, "")
	image := fs.String("image", "", "")
	if err := parse(fs, []string{"dev", "--cpu", "4", "--image=debian:13"}); err != nil {
		t.Fatal(err)
	}
	if fs.Arg(0) != "dev" || *cpu != 4 || *image != "debian:13" {
		t.Fatalf("got %v, %d, %s", fs.Args(), *cpu, *image)
	}
}
