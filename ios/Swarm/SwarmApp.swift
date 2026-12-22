import AVFoundation
import Mobile
import SwiftUI

@main
struct SwarmApp: App {
    @UIApplicationDelegateAdaptor private var appDelegate: AppDelegate

    init() {
        // Plays with the silent switch on, like any video app.
        try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
        clearShared() // what a closed app could not delete
        MobileSetVpn(vpnMode, dataDir) // before anything goes out
        applySharing() // before the report
        MobileReportOpen("ios", appVersion, vpnMode, dataDir)
        MobileSync(cacheDir)
    }

    var body: some Scene {
        WindowGroup { RootView() }
    }
}

/// Owns the allowed orientations, so the player's full-screen button can pin landscape.
final class AppDelegate: NSObject, UIApplicationDelegate {
    static var orientations: UIInterfaceOrientationMask = .allButUpsideDown

    func application(_ application: UIApplication, supportedInterfaceOrientationsFor window: UIWindow?) -> UIInterfaceOrientationMask {
        Self.orientations
    }

    /// A TV mirrored over AirPlay shows only the video (TVScreen.swift).
    func application(_ application: UIApplication,
                     didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        TVScreen.shared.watch()
        return true
    }
}

struct Channel: Identifiable { let id: String }

let cacheDir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].path

/// Where the core keeps the lists, the played channels and WARP's account:
/// persistent (iOS may empty the caches), and out of the backups so the
/// account never leaves the device. The lists have a copy that is backed up
/// (AppModel.keepCopy).
let dataDir: String = {
    var dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
    try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    var values = URLResourceValues()
    values.isExcludedFromBackup = true
    try? dir.setResourceValues(values)
    return dir.path
}()

/// Deletes the files written to be shared (a backup, a list as .m3u): they hold
/// the lists' links, which may carry a password.
func clearShared() {
    let tmp = FileManager.default.temporaryDirectory
    for f in (try? FileManager.default.contentsOfDirectory(at: tmp, includingPropertiesForKeys: nil)) ?? [] {
        let name = f.lastPathComponent
        if name.hasSuffix(".m3u") || name.hasPrefix("swarm-lists-") && name.hasSuffix(".json") {
            try? FileManager.default.removeItem(at: f)
        }
    }
}

/// How the app reaches the network: "auto" (direct, WARP if nothing connects), "on" or "off".
let vpnModeKey = "vpn_mode"
var vpnMode: String { UserDefaults.standard.string(forKey: vpnModeKey) ?? "auto" }

/// What this phone serves to the others watching: "normal", "limited" or "off".
let uploadModeKey = "upload_mode"
/// Whether the app tells canalpeer.com it was opened and what starts playing.
let statsKey = "stats_on"

/// A sharing choice in the core's terms: kB/s, 0 for no limit, negative for
/// nothing. Limited is 1 Mbit/s, as in the other apps.
func uploadKbps(_ mode: String) -> Int64 {
    switch mode {
    case "off": return -1
    case "limited": return 125
    default: return 0
    }
}

/// Hands the core both choices; a channel that is playing follows at once.
func applySharing() {
    let stored = UserDefaults.standard
    MobileSetUpload(uploadKbps(stored.string(forKey: uploadModeKey) ?? "normal"))
    MobileSetStats(stored.object(forKey: statsKey) as? Bool ?? true)
}

/// The core's own parsing: a content id or any acestream:// link, nil if neither.
func normalize(_ s: String) -> String? {
    var err: NSError?
    let id = MobileNormalize(s.trimmingCharacters(in: .whitespacesAndNewlines), &err)
    return err == nil && !id.isEmpty ? id : nil
}

let appVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""

/// A text in the viewer's language. The texts are Android's own
/// (scripts/ios-strings.py), under the same names.
func t(_ key: String, _ args: CVarArg...) -> String {
    let text = NSLocalizedString(key, comment: "")
    // Without values a text is shown as it is: a "%" in it is a percent sign.
    return args.isEmpty ? text : String(format: text, arguments: args)
}
