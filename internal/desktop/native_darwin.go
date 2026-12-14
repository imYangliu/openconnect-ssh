package desktop

import (
	"errors"
	"os/exec"
	"reflect"
	"runtime"
	"structs"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

func sel(name string) objc.SEL  { return objc.RegisterName(name) }
func class(name string) objc.ID { return objc.ID(objc.GetClass(name)) }
func ns(s string) objc.ID       { return class("NSString").Send(sel("stringWithUTF8String:"), s) }
func auto(id objc.ID) objc.ID   { return id.Send(sel("autorelease")) }

type imageSize struct {
	_             structs.HostLayout
	Width, Height float64
}

type macTray struct {
	app                         *app
	application, delegate, item objc.ID
	icons                       map[string]objc.ID
	previous                    View
	actions                     []Action
}

func (t *macTray) icon(state string) objc.ID {
	if id := t.icons[state]; id != 0 {
		return id
	}
	data := IconPNG(state, 72)
	raw := class("NSData").Send(sel("dataWithBytes:length:"), unsafe.Pointer(&data[0]), uintptr(len(data)))
	runtime.KeepAlive(data)
	image := class("NSImage").Send(sel("alloc")).Send(sel("initWithData:"), raw)
	image.Send(sel("setSize:"), imageSize{Width: 18, Height: 18})
	t.icons[state] = image
	return image
}
func (t *macTray) menu(items []Item) objc.ID {
	menu := auto(class("NSMenu").Send(sel("new")))
	menu.Send(sel("setAutoenablesItems:"), false)
	for _, item := range items {
		if item.Title == "" {
			menu.Send(sel("addItem:"), class("NSMenuItem").Send(sel("separatorItem")))
			continue
		}
		var action objc.SEL
		if item.Action.Kind != "" {
			action = sel("activateItem:")
		}
		m := auto(class("NSMenuItem").Send(sel("alloc")).Send(sel("initWithTitle:action:keyEquivalent:"), ns(item.Title), action, ns("")))
		if len(item.Children) > 0 {
			m.Send(sel("setSubmenu:"), t.menu(item.Children))
		}
		if item.Disabled {
			m.Send(sel("setEnabled:"), false)
		}
		if item.Checked {
			m.Send(sel("setState:"), 1)
		}
		if action != 0 {
			t.actions = append(t.actions, item.Action)
			m.Send(sel("setTag:"), len(t.actions))
			m.Send(sel("setTarget:"), t.delegate)
		}
		menu.Send(sel("addItem:"), m)
	}
	return menu
}

func (t *macTray) activate(_ objc.ID, _ objc.SEL, sender objc.ID) {
	index := int(sender.Send(sel("tag"))) - 1
	if index < 0 || index >= len(t.actions) {
		return
	}
	a := t.actions[index]
	switch a.Kind {
	case "quit":
		t.application.Send(sel("terminate:"), objc.ID(0))
	case "copy":
		board := class("NSPasteboard").Send(sel("generalPasteboard"))
		board.Send(sel("clearContents"))
		board.Send(sel("setString:forType:"), ns(a.Value), ns("public.utf8-plain-text"))
	default:
		t.app.dispatch(a)
	}
}

func (t *macTray) update(v View) {
	if reflect.DeepEqual(t.previous, v) {
		return
	}
	button := t.item.Send(sel("button"))
	button.Send(sel("setImage:"), t.icon(v.State))
	button.Send(sel("setToolTip:"), ns(v.Tip))
	t.actions = nil
	t.item.Send(sel("setMenu:"), t.menu(v.Items))
	t.previous = v
}
func (t *macTray) refresh(_ objc.ID, _ objc.SEL, _ objc.ID) {
	pool := class("NSAutoreleasePool").Send(sel("new"))
	defer pool.Send(sel("drain"))
	t.update(t.app.view())
	select {
	case text := <-t.app.messages:
		t.notify(text)
	default:
	}
}

func (t *macTray) notify(text string) {
	// UNUserNotificationCenter needs a bundle identifier. A standalone
	// command-line launch can still display the notice in its tooltip.
	button := t.item.Send(sel("button"))
	button.Send(sel("setToolTip:"), ns(text))
	if class("NSBundle").Send(sel("mainBundle")).Send(sel("bundleIdentifier")) == 0 {
		return
	}
	center := class("UNUserNotificationCenter").Send(sel("currentNotificationCenter"))
	if center == 0 {
		return
	}
	completion := objc.NewBlock(func(_ objc.Block, granted bool, _ objc.ID) {
		if !granted {
			return
		}
		pool := class("NSAutoreleasePool").Send(sel("new"))
		defer pool.Send(sel("drain"))
		content := auto(class("UNMutableNotificationContent").Send(sel("new")))
		content.Send(sel("setTitle:"), ns("Tunless"))
		content.Send(sel("setBody:"), ns(text))
		key := class("NSUUID").Send(sel("UUID")).Send(sel("UUIDString"))
		request := class("UNNotificationRequest").Send(sel("requestWithIdentifier:content:trigger:"), key, content, objc.ID(0))
		center.Send(sel("addNotificationRequest:withCompletionHandler:"), request, objc.ID(0))
	})
	defer completion.Release()
	center.Send(sel("requestAuthorizationWithOptions:completionHandler:"), uintptr(4), completion)
}

func nativeRun(a *app, test bool) error {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		return err
	}
	_, _ = purego.Dlopen("/System/Library/Frameworks/UserNotifications.framework/UserNotifications", purego.RTLD_GLOBAL|purego.RTLD_LAZY)
	pool := class("NSAutoreleasePool").Send(sel("new"))
	defer pool.Send(sel("drain"))
	t := &macTray{app: a, icons: make(map[string]objc.ID)}
	t.application = class("NSApplication").Send(sel("sharedApplication"))
	t.application.Send(sel("setActivationPolicy:"), 1) // Accessory: status bar, no Dock window.
	delegate, err := objc.RegisterClass("TunlessMenuDelegate", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		{Cmd: sel("activateItem:"), Fn: t.activate},
		{Cmd: sel("refresh:"), Fn: t.refresh},
	})
	if err != nil {
		return err
	}
	t.delegate = objc.ID(delegate).Send(sel("new"))
	defer t.delegate.Send(sel("release"))
	bar := class("NSStatusBar").Send(sel("systemStatusBar"))
	t.item = bar.Send(sel("statusItemWithLength:"), float64(26))
	if t.item == 0 {
		return errors.New("could not create macOS status item")
	}
	defer bar.Send(sel("removeStatusItem:"), t.item)
	if test {
		t.update(demoView())
		if len(t.actions) < 5 || t.item.Send(sel("menu")) == 0 || t.item.Send(sel("button")).Send(sel("image")) == 0 {
			return errors.New("incomplete menu")
		}
		return nil
	}
	t.update(a.view())
	timer := class("NSTimer").Send(sel("scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:"), time.Second.Seconds(), t.delegate, sel("refresh:"), objc.ID(0), true)
	defer timer.Send(sel("invalidate"))
	t.application.Send(sel("run"))
	return nil
}

func openText(path string) error {
	return exec.Command("/usr/bin/open", "-a", "TextEdit", path).Run()
}
func runCLI(exe string, args []string, interactive bool) error {
	if !interactive {
		return exec.Command(exe, args...).Run()
	}
	// Quote each argv item inside AppleScript, never interpolate user paths
	// or names into the script itself.
	const script = `on run argv
 set invocation to ""
 repeat with argument in argv
  set invocation to invocation & quoted form of (argument as text) & " "
 end repeat
 tell application "Terminal"
  activate
  do script invocation
 end tell
end run`
	params := append([]string{"-e", script, "--", exe}, args...)
	return exec.Command("/usr/bin/osascript", params...).Run()
}
