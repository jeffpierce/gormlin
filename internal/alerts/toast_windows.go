//go:build windows

package alerts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

type windowsToastSender struct{}

func NewNativeToastSender(*slog.Logger) ToastSender { return windowsToastSender{} }
func (windowsToastSender) Available() bool          { return true }
func (windowsToastSender) Send(ctx context.Context, notice ToastNotice) error {
	if strings.TrimSpace(notice.Title) == "" || strings.TrimSpace(notice.Body) == "" {
		return fmt.Errorf("alerts: toast title and message are required")
	}
	if strings.TrimSpace(notice.Event.ID) == "" {
		return fmt.Errorf("alerts: toast event identity is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encodeToast(buildToastScript(notice)))
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("alerts: powershell toast failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
func encodeToast(script string) string {
	codes := utf16.Encode([]rune(script))
	raw := make([]byte, len(codes)*2)
	for i, c := range codes {
		binary.LittleEndian.PutUint16(raw[i*2:], c)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// buildToastScript renders the delivery script for one notice.
//
// The toast's `launch` attribute and its one `<action>` both carry the same
// activation URI from ToastLaunchArgument, with activationType="protocol", so
// clicking either the body or the button activates the registered gormlin:
// protocol with this event's exact identity. Tag/Group give the OS that identity
// too, so a re-raised event replaces its own notification instead of stacking a
// duplicate.
//
// The action leads somewhere now, which is the whole condition for showing one:
// activation_windows.go registers the protocol, internal/singleinstance forwards
// the click to the running host rather than starting a second one, and
// Authority.Activate resolves the identity to an exact event - reporting a
// settled or replaced hold as such instead of selecting a neighbour.
func buildToastScript(notice ToastNotice) string {
	activation := xmlEscape(ToastLaunchArgument(notice.Event))
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$aumid = 'HKCU:\Software\Classes\AppUserModelId\Gormlin'
New-Item -Path $aumid -Force > $null
New-ItemProperty -Path $aumid -Name DisplayName -Value 'Gormlin' -PropertyType String -Force > $null
[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
[Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom, ContentType = WindowsRuntime] > $null
$xml = New-Object Windows.Data.Xml.Dom.XmlDocument
$xml.LoadXml('<toast duration="short" activationType="protocol" launch="%s"><visual><binding template="ToastGeneric"><text>%s</text><text>%s</text></binding></visual><actions><action content="%s" activationType="protocol" arguments="%s"/></actions></toast>')
$toast = New-Object Windows.UI.Notifications.ToastNotification $xml
$toast.Tag = '%s'
$toast.Group = '%s'
[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('Gormlin').Show($toast)`,
		activation, xmlEscape(notice.Title), xmlEscape(notice.Body),
		xmlEscape(ToastActionContent), activation,
		ToastTag(notice.Event.ID), ToastGroup)
}
func xmlEscape(value string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}
