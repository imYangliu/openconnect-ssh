package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsLogonTask(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Tunless 测试 & data")
	exe := filepath.Join(root, "tunless.exe")
	path := filepath.Join(root, "campus.yaml")
	task, err := newTask(exe, path)
	if err != nil {
		t.Fatal(err)
	}
	tray, err := taskFor(filepath.Join(root, "tunless-tray.exe"), path, true)
	if err != nil || tray.name == task.name || strings.Contains(tray.document, "service start") || !strings.Contains(tray.document, "tunless-tray.exe") || !strings.Contains(tray.document, "--config") {
		t.Fatal("tray and daemon definitions must be separate", err)
	}
	if !task.matches(task.document) || task.matches(strings.Replace(task.document, task.name, "unrelated", 1)) {
		t.Fatal("wrong ownership check")
	}
	for _, want := range []string{"<LogonTrigger>", task.owner, "InteractiveToken", "LeastPrivilege", "&amp;", "service start --config", "<Command>"} {
		if !strings.Contains(task.document, want) {
			t.Fatalf("missing %q in task definition", want)
		}
	}
	for _, invalid := range []string{"relative", path + "\nnext", path + "\"test"} {
		if _, err = newTask(exe, invalid); err == nil {
			t.Fatal("invalid path accepted")
		}
	}
	// TASK_VALIDATE_ONLY does not create or modify any task.
	if os.Getenv("TUNLESS_TEST_SCHEDULER") == "1" {
		ctx := context.Background()
		if err = tray.apply(ctx, taskValidate); err != nil {
			t.Fatal("tray logon XML", err)
		}
		if err = task.apply(ctx, taskValidate); err != nil {
			t.Fatalf("Task Scheduler rejected XML: %v", err)
		}
		if ok, e := Installed(ctx, exe, path); ok || e != nil {
			t.Fatalf("expected no registration, got installed=%v err=%v", ok, e)
		}
	}
}
