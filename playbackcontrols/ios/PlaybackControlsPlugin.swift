import UIKit

final class PlaybackControlsPlugin: NSObject, MyGoPlugin {
    private var revision = 0
    private var originalBrightness: CGFloat?

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        let screen = PluginHost.window?.windowScene?.screen ?? UIScreen.main
        let next = args["revision"] as? Int ?? 0
        switch method {
        case "prepareResumeFrame":
            if let player = resumeVideoPlayer(), let item = player.currentItem {
                _ = resumeVideoOutput(item)
            }
        case "resumeFrame":
            captureResumeVideoFrame(reply)
            return
        case "levels":
            reply(.success(["brightness": screen.brightness, "deviceVolume": false]))
            return
        case "brightness":
            if next > revision, let value = args["value"] as? Double {
                revision = next
                if originalBrightness == nil { originalBrightness = screen.brightness }
                screen.brightness = CGFloat(max(0.03, min(1, value)))
            }
        case "restoreBrightness":
            if next > revision {
                revision = next
                if let originalBrightness { screen.brightness = originalBrightness }
                originalBrightness = nil
            }
        default:
            reply(.failure(PluginFailure("NoMethod", method)))
            return
        }
        reply(.success(nil))
    }
}
