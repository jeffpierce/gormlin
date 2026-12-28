// Scratch: click x y | type text | left n | return, posted as a person's mouse and keyboard.
import AppKit
let a = CommandLine.arguments, src = CGEventSource(stateID: .hidSystemState)
func key(_ code: CGKeyCode, _ text: String? = nil) {
  for down in [true, false] {
    let e = CGEvent(keyboardEventSource: src, virtualKey: code, keyDown: down)!
    if let text { let u = Array(text.utf16); e.keyboardSetUnicodeString(stringLength: u.count, unicodeString: u) }
    e.post(tap: .cghidEventTap); usleep(15_000)
  }
}
switch a[1] {
case "click":
  let at = CGPoint(x: Double(a[2])!, y: Double(a[3])!)
  for t in [CGEventType.mouseMoved, .leftMouseDown, .leftMouseUp] { CGEvent(mouseEventSource: src, mouseType: t, mouseCursorPosition: at, mouseButton: .left)!.post(tap: .cghidEventTap); usleep(30_000) }
case "type": for c in a[2] { key(c == " " ? 49 : 0, String(c)) }
case "left": for _ in 0..<Int(a[2])! { key(123) }
default: key(36)
}
