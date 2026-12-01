package alerts

import "testing"

// realToastCLIXML is the shape Windows actually returned at the 0.1.1190 boot
// (gormlin.log.jsonl 2026-11-30 20:33:03-20:33:37 PT, 'alerts toast failed'):
// the message is split over three Error elements and the closing quote sits
// alone in the third, so the first line has no closing quote.
const realToastCLIXML = "#< CLIXML\r\n<Objs Version=\"1.1.0.1\" xmlns=\"http://schemas.microsoft.com/powershell/2004/04\">" +
	"<Obj S=\"progress\" RefId=\"0\"><TN RefId=\"0\"><T>System.Management.Automation.PSCustomObject</T><T>System.Object</T></TN>" +
	"<MS><I64 N=\"SourceId\">1</I64><PR N=\"Record\"><AV>Preparing modules for first use.</AV><AI>0</AI><Nil /><PI>-1</PI><PC>-1</PC>" +
	"<T>Completed</T><SR>-1</SR><SD> </SD></PR></MS></Obj>" +
	"<S S=\"Error\">Exception calling \"CreateToastNotifier\" with \"1\" argument(s): \"The notification platform is unavailable._x000D__x000A_</S>" +
	"<S S=\"Error\">The notification platform is unavailable._x000D__x000A_</S>" +
	"<S S=\"Error\">\"_x000D__x000A_</S>" +
	"<S S=\"Error\">At line:12 char:1_x000D__x000A_</S>" +
	"<S S=\"Error\">+ [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotif ..._x000D__x000A_</S>" +
	"<S S=\"Error\">    + CategoryInfo          : NotSpecified: (:) [], ParentContainsErrorRecordException_x000D__x000A_</S>" +
	"<S S=\"Error\">    + FullyQualifiedErrorId : Exception_x000D__x000A_</S>" +
	"<S S=\"Error\"> _x000D__x000A_</S></Objs>"

// Sonnet review of toastwarn 576f2aa98 (Mon 2026-11-30 ~21:10 PT): on the real
// record nativeToastCause returned the whole 'Exception calling ...' line.
func TestRealSplitCLIXMLCauseIsTheMessage(t *testing.T) {
	got := nativeToastCause("alerts: powershell toast failed: exit status 1 (" + realToastCLIXML + ")")
	if got != "The notification platform is unavailable." {
		t.Fatalf("nativeToastCause(real record) = %q, want the platform message", got)
	}
}
