package virtualmachine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"fbx/pkg/localstate"
)

func lockLifecycle(ctx context.Context, home string) (func(), error) {
	base := filepath.Join(home, "vms")
	if err := os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	return localstate.Lock(ctx, filepath.Join(base, ".lifecycle.lock"))
}

func checkPendingDeletion(home, name string) error {
	_, err := os.Lstat(filepath.Join(home, "deletions", name+".json"))
	if err == nil {
		return errors.New("unfinished VM deletion; retry fbx vm delete first")
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return localstate.Write(path, append(data, '\n'))
}
