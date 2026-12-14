package service

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

type logonTask struct {
	name, owner, document string
}
type taskAction int

const (
	taskValidate     taskAction = 1 // TASK_VALIDATE_ONLY
	taskCreate       taskAction = 2 // TASK_CREATE (never replace an existing registration)
	taskQuery        taskAction = -1
	taskDelete       taskAction = -2
	interactiveToken            = 3
)

var errTaskMissing = errors.New("no Tunless logon task for this configuration")

func newTask(executable, path string) (logonTask, error) { return taskFor(executable, path, false) }
func taskFor(executable, path string, tray bool) (logonTask, error) {
	if !filepath.IsAbs(executable) || !filepath.IsAbs(path) || strings.ContainsAny(executable+path, "\x00\r\n\"") {
		return logonTask{}, errors.New("logon task requires absolute single-line paths")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return logonTask{}, err
	}
	owner := user.User.Sid.String()
	path = filepath.Clean(path)
	name := "Tunless-" + Label(owner+"\x00"+strings.ToLower(path))
	escape := func(v string) string { var b strings.Builder; xml.EscapeText(&b, []byte(v)); return b.String() }
	args := windows.ComposeCommandLine([]string{"service", "start", "--config", path})
	if tray {
		name = "Tunless-Tray-" + Label(owner+"\x00"+strings.ToLower(path))
		args = windows.ComposeCommandLine([]string{"--config", path})
	}
	doc := fmt.Sprintf(`<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<RegistrationInfo><Description>Tunless logon %s</Description></RegistrationInfo>
<Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId></LogonTrigger></Triggers>
<Principals><Principal id="User"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
<Settings>
<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
<StartWhenAvailable>true</StartWhenAvailable>
<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
</Settings>
<Actions Context="User"><Exec><Command>%s</Command><Arguments>%s</Arguments></Exec></Actions>
</Task>`, name, owner, owner, escape(executable), escape(args))
	return logonTask{name, owner, doc}, nil
}

func oleCode(err error, hr uint32) bool {
	var e *ole.OleError
	if !errors.As(err, &e) {
		return false
	}
	if uint32(e.Code()) == hr {
		return true
	}
	// IDispatch reports scheduler failures inside DISP_E_EXCEPTION.
	var detail ole.EXCEPINFO
	return errors.As(e.SubError(), &detail) && detail.SCODE() == hr
}

// All automation objects, including returned variants, stay on one COM thread.
func (task logonTask) apply(ctx context.Context, action taskAction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil && !oleCode(err, 1) {
		return err
	}
	defer ole.CoUninitialize()
	unknown, err := oleutil.CreateObject("Schedule.Service")
	if err != nil {
		return err
	}
	defer unknown.Release()
	scheduler, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer scheduler.Release()
	connected, err := oleutil.CallMethod(scheduler, "Connect")
	if err != nil {
		return err
	}
	defer connected.Clear()
	root, err := oleutil.CallMethod(scheduler, "GetFolder", "\\")
	if err != nil {
		return err
	}
	defer root.Clear()
	folder := root.ToIDispatch()
	if folder == nil {
		return errors.New("Task Scheduler is unavailable")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	switch action {
	case taskValidate, taskCreate:
		result, err := oleutil.CallMethod(folder, "RegisterTask", task.name, task.document, int32(action), task.owner, nil, int32(interactiveToken), nil)
		if result != nil {
			result.Clear()
		}
		if oleCode(err, 0x800700b7) {
			return errors.New("Tunless logon task already exists; use service uninstall before reinstalling")
		}
		return err
	case taskQuery, taskDelete:
		item, err := oleutil.CallMethod(folder, "GetTask", task.name)
		if oleCode(err, 0x80070002) {
			return errTaskMissing
		}
		if err != nil {
			return err
		}
		defer item.Clear()
		if item.ToIDispatch() == nil {
			return errTaskMissing
		}
		doc, err := oleutil.GetProperty(item.ToIDispatch(), "Xml")
		if err != nil {
			return err
		}
		defer doc.Clear()
		if !task.matches(doc.ToString()) {
			return errors.New("refusing to manage an unrelated task with the same name")
		}
		if action == taskQuery {
			return nil
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		result, err := oleutil.CallMethod(folder, "DeleteTask", task.name, int32(0))
		if result != nil {
			result.Clear()
		}
		return err
	}
	return errors.New("unknown logon task operation")
}

func (task logonTask) matches(doc string) bool {
	// A BSTR is already Unicode even when the returned XML declaration says UTF-16.
	start := strings.Index(doc, "<Task")
	if start < 0 {
		return false
	}
	var info struct {
		Description string `xml:"RegistrationInfo>Description"`
	}
	return xml.Unmarshal([]byte(doc[start:]), &info) == nil && info.Description == "Tunless logon "+task.name
}
