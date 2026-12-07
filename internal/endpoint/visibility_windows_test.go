//go:build windows

package endpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/thortain/tendril-public/internal/protocol"
	"golang.org/x/sys/windows"
)

type childVisibility struct {
	ConsolePresent bool   `json:"console_present"`
	ConsoleVisible bool   `json:"console_visible"`
	WindowCreated  bool   `json:"window_created"`
	WindowVisible  bool   `json:"window_visible"`
	Error          string `json:"error,omitempty"`
}

// Initialization runs before testing's flag parser, allowing this real child
// executable to stand in for adb.exe, including its fixed -s argument prefix.
func init() {
	if os.Getenv("TENDRIL_TEST_WINDOW_PROBE") != "1" {
		return
	}
	runtime.LockOSThread()
	user := windows.NewLazySystemDLL("user32.dll")
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	visible := user.NewProc("IsWindowVisible")
	console, _, _ := kernel.NewProc("GetConsoleWindow").Call()
	shown, _, _ := visible.Call(console)
	report := childVisibility{ConsolePresent: console != 0, ConsoleVisible: shown != 0}
	var startup windows.StartupInfo
	kernel.NewProc("GetStartupInfoW").Call(uintptr(unsafe.Pointer(&startup)))
	// Never deliberately display a GUI during a failed regression check.
	if startup.Flags&windows.STARTF_USESHOWWINDOW == 0 || startup.ShowWindow != windows.SW_HIDE {
		report.Error = "hidden startup missing; visible-window probe refused"
	} else {
		class, _ := windows.UTF16PtrFromString("STATIC")
		title, _ := windows.UTF16PtrFromString("Tendril hidden child probe")
		hwnd, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x00cf0000, 0, 0, 100, 100, 0, 0, 0, 0)
		if hwnd == 0 {
			report.Error = fmt.Sprint(err)
		} else {
			report.WindowCreated = true
			// SW_SHOWDEFAULT makes an actual GUI window honor the launcher hint.
			user.NewProc("ShowWindow").Call(hwnd, windows.SW_SHOWDEFAULT)
			shown, _, _ = visible.Call(hwnd)
			report.WindowVisible = shown != 0
			user.NewProc("DestroyWindow").Call(hwnd)
		}
	}
	b, _ := json.Marshal(report)
	fmt.Printf("VISIBILITY=%s\r\n", b)
	os.Exit(0)
}

func requireHiddenChild(t *testing.T, output []byte, consoleAllowed bool) {
	t.Helper()
	start := bytes.Index(output, []byte("VISIBILITY="))
	if start < 0 {
		t.Fatal("child visibility observation missing")
	}
	var report childVisibility
	if err := json.NewDecoder(bytes.NewReader(output[start+len("VISIBILITY="):])).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if report.Error != "" || !report.WindowCreated || report.WindowVisible || report.ConsoleVisible || (!consoleAllowed && report.ConsolePresent) {
		t.Fatalf("child window observation: %+v", report)
	}
}

func TestWindowsADBAndNativeChildrenStayHidden(t *testing.T) {
	t.Setenv("TENDRIL_TEST_WINDOW_PROBE", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stdout, stderr, err := adbClient(ctx, protocol.Config{ADBPath: os.Args[0], ADBSerial: "test-only-device"}, "get-state")
	if err != nil {
		t.Fatalf("ADB child probe: %v stderr=%s", err, stderr)
	}
	requireHiddenChild(t, stdout, false)
	result, state := execute(ctx, protocol.Request{Executable: os.Args[0]}, func() error { return nil })
	if state != "succeeded" {
		t.Fatalf("native child probe: %s %s", state, result.Error)
	}
	requireHiddenChild(t, result.Stdout, false)
}

func TestWindowsConPTYChildHasNoVisibleWindow(t *testing.T) {
	t.Setenv("TENDRIL_TEST_WINDOW_PROBE", "1")
	b, err := newPtyBackend(240, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Cleanup()
	if err = b.Start(syscall.EscapeArg(os.Args[0])); err != nil {
		t.Fatal(err)
	}
	output := make(chan []byte, 1)
	go func() {
		var data []byte
		buf := make([]byte, 4096)
		for {
			n, err := b.ReadOutput(buf)
			data = append(data, buf[:n]...)
			if err != nil {
				break
			}
		}
		output <- data
	}()
	select {
	case data := <-output:
		if exit := b.WaitExit(); exit != 0 {
			t.Fatalf("ConPTY child exit=%d", exit)
		}
		requireHiddenChild(t, data, true)
	case <-time.After(10 * time.Second):
		t.Fatal("ConPTY visibility probe did not exit")
	}
}
