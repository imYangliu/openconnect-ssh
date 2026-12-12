package service

import (
	"context"
	"errors"
)

func TrayInstalled(ctx context.Context, exe, path string) (bool, error) {
	task, err := taskFor(exe, path, true)
	if err != nil {
		return false, err
	}
	err = task.apply(ctx, taskQuery)
	if errors.Is(err, errTaskMissing) {
		return false, nil
	}
	return err == nil, err
}
func SetTrayStartup(ctx context.Context, exe, path string, enabled bool) error {
	task, err := taskFor(exe, path, true)
	if err != nil {
		return err
	}
	if enabled {
		return task.apply(ctx, taskCreate)
	}
	return task.apply(ctx, taskDelete)
}
