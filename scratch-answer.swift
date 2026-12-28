// Waits until macOS asks about the local network for <app>, keeps the picture, presses <Allow|Don't Allow>. Others are refused.
import AppKit
import Vision
setlinebuf(stdout)
let app = CommandLine.arguments[1], answer = CommandLine.arguments[2], seconds = Double(CommandLine.arguments[3])!, keep = CommandLine.arguments[4]
let clock = DateFormatter(); clock.dateFormat = "HH:mm:ss.SSS"; clock.timeZone = TimeZone(identifier: "UTC")
let screen = CGDisplayBounds(CGMainDisplayID())
func look() -> [VNRecognizedTextObservation] {
  let p = Process(); p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture"); p.arguments = ["-x", keep]; try! p.run(); p.waitUntilExit()
  guard let image = NSImage(contentsOfFile: keep)?.cgImage(forProposedRect: nil, context: nil, hints: nil) else { return [] }
  let r = VNRecognizeTextRequest(); try? VNImageRequestHandler(cgImage: image).perform([r]); return r.results ?? []
}
func press(_ button: String, _ lines: [VNRecognizedTextObservation]) {
  guard let line = lines.first(where: { let t = $0.topCandidates(1).first!.string; return button == "Allow" ? t == "Allow" : t.hasSuffix("t Allow") && t.hasPrefix("Don") }) else { print("no button \(button)"); return }
  let at = CGPoint(x: screen.minX + line.boundingBox.midX * screen.width, y: screen.minY + (1 - line.boundingBox.midY) * screen.height)
  for type in [CGEventType.mouseMoved, .leftMouseDown, .leftMouseUp] {
    CGEvent(mouseEventSource: CGEventSource(stateID: .hidSystemState), mouseType: type, mouseCursorPosition: at, mouseButton: .left)!.post(tap: .cghidEventTap); usleep(100_000)
  }
}
let end = Date() + seconds
while Date() < end {
  let lines = look(), text = lines.map { $0.topCandidates(1).first!.string }.joined(separator: " | ")
  if text.range(of: "to find.*networks", options: .regularExpression) == nil { usleep(300_000); continue }
  let ours = text.range(of: app + ".{1,4}to find", options: .regularExpression) != nil || text.range(of: "Allow .{0,3}" + app, options: .regularExpression) != nil
  print("\(clock.string(from: Date())) macOS asks\(ours ? " for \(app)" : " for ANOTHER app"): \(text)")
  press(ours ? answer : "Don't Allow", lines); sleep(1)
  if ours { print("\(clock.string(from: Date())) pressed \(answer)"); exit(0) }
}
print("\(clock.string(from: Date())) macOS did not ask for \(app) within \(Int(seconds)) s")