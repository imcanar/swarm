import AVFoundation
import SwiftUI
import UIKit

/// A second screen: a TV the iPhone mirrors to over AirPlay, or one on a cable.
/// When iOS gives the app a scene on it, a window of ours covers it, so the TV
/// shows only the video, full screen and in its own shape, while the phone keeps
/// the controls. Otherwise the TV copies the phone's screen, controls and all.
///
/// The scene is taken as it connects, not asked for in Info.plist or in the app
/// delegate: a scene manifest stops Picture in Picture, and answering the
/// delegate's scene question leaves the app's own SwiftUI window empty.
final class TVScreen: ObservableObject {
    static let shared = TVScreen()
    private var window: UIWindow?
    /// The TV's scene, by identity: the window lets go of its scene as it disconnects.
    private var sceneID: ObjectIdentifier?
    private var watching: [NSObjectProtocol] = []

    /// Starts looking out for a TV; called once, at launch.
    func watch() {
        guard watching.isEmpty else { return }
        let center = NotificationCenter.default
        watching = [
            center.addObserver(forName: UIScene.willConnectNotification, object: nil, queue: .main) { [weak self] n in
                guard let scene = n.object as? UIWindowScene else { return }
                self?.attach(scene)
            },
            center.addObserver(forName: UIScene.didDisconnectNotification, object: nil, queue: .main) { [weak self] n in
                guard let self, let scene = n.object as? UIScene, ObjectIdentifier(scene) == self.sceneID else { return }
                self.window = nil
                self.sceneID = nil
                self.connected = false
            },
        ]
        // A TV already mirroring when the app opens.
        for case let scene as UIWindowScene in UIApplication.shared.connectedScenes { attach(scene) }
    }

    private func attach(_ scene: UIWindowScene) {
        guard scene.session.role == .windowExternalDisplayNonInteractive, ObjectIdentifier(scene) != sceneID else { return }
        let w = UIWindow(windowScene: scene)
        let host = UIHostingController(rootView: TVView())
        host.view.backgroundColor = .black
        w.rootViewController = host
        w.windowLevel = .normal + 1 // over anything else put on that screen
        w.isHidden = false
        window = w
        sceneID = ObjectIdentifier(scene)
        connected = true
    }

    /// The layer the TV shows. The player's FrameSink feeds it while a TV is there.
    let layer = AVSampleBufferDisplayLayer()
    @Published fileprivate(set) var connected = false
    /// A channel is playing on it; otherwise the TV shows the mark.
    @Published var playing = false

    private init() {
        layer.videoGravity = .resizeAspect
        layer.backgroundColor = UIColor.black.cgColor
    }

    /// Takes the last picture off the TV.
    func clear() {
        if #available(iOS 17, *) {
            layer.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil)
        } else {
            layer.flushAndRemoveImage()
        }
    }
}

/// What the TV shows: the channel, or the mark while nothing plays.
private struct TVView: View {
    @ObservedObject private var tv = TVScreen.shared

    var body: some View {
        ZStack {
            Color.black.ignoresSafeArea()
            if tv.playing {
                TVLayerView().ignoresSafeArea()
            } else {
                VStack(spacing: 24) {
                    Image("Mark").resizable().frame(width: 160, height: 160)
                    Text("swarm").font(.outfit(.largeTitle, .bold)).foregroundColor(.ink)
                }
            }
        }
    }
}

private struct TVLayerView: UIViewRepresentable {
    @AppStorage("picture") private var picture = Picture.fit

    func makeUIView(context: Context) -> SampleView { SampleView(TVScreen.shared.layer) }
    func updateUIView(_ uiView: SampleView, context: Context) { uiView.picture = picture }
}

/// On the phone while the channel plays on the TV: the phone is the remote.
struct OnTVCard: View {
    var body: some View {
        VStack(spacing: 16) {
            Image(systemName: "airplayvideo").font(.system(size: 52)).foregroundStyle(Color.accent)
                .accessibilityHidden(true)
            Text(t("tv_playing")).font(.outfit(.title3, .semibold)).foregroundStyle(Color.ink)
            Text(t("tv_playing_how")).font(.outfit(.footnote)).foregroundStyle(Color.muted)
                .multilineTextAlignment(.center)
        }
        .frame(maxWidth: 340)
        .padding(24)
    }
}
