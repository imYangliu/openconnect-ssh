package browser

import (
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A suspended launch lets us attach a job before Chromium can create helpers.
// Only processes in this dedicated job are terminated on cancellation.
func startBrowser(cmd *exec.Cmd) (<-chan struct{}, func(), error) {
	if cmd.Err != nil {
		return nil, nil, cmd.Err
	}
	if !strings.EqualFold(filepath.Ext(cmd.Path), ".exe") {
		return nil, nil, errors.New("expected a browser executable")
	}
	exe, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return nil, nil, err
	}
	args, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return nil, nil, err
	}
	env := slices.Clone(cmd.Env)
	slices.SortFunc(env, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		windows.CloseHandle(job)
		return nil, nil, err
	}
	var info windows.StartupInfo
	info.Cb = uint32(unsafe.Sizeof(info))
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_UNICODE_ENVIRONMENT)
	if err = windows.CreateProcess(exe, args, nil, nil, false, flags, &block[0], nil, &info, &pi); err != nil {
		windows.CloseHandle(job)
		return nil, nil, err
	}
	defer windows.CloseHandle(pi.Thread)
	if err = windows.AssignProcessToJobObject(job, pi.Process); err == nil {
		_, err = windows.ResumeThread(pi.Thread)
	}
	if err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		windows.CloseHandle(job)
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.CloseHandle(pi.Process)
		close(done)
	}()
	stop := func() {
		// Browser.close gets first chance to flush the dedicated profile.
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		windows.CloseHandle(job)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	return done, stop, nil
}
