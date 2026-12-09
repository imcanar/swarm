import CryptoKit
import Mobile
import SwiftUI

/// Channel logos: downloaded by the core (MobileLogo: the app's route, http
/// links too, GitHub and Wikimedia links fixed), shrunk once to the size
/// they are drawn at, and kept in memory and in the caches folder, so a list
/// scrolls without downloading its logos again.
actor LogoStore {
    static let shared = LogoStore()

    private let memory = NSCache<NSString, UIImage>()
    private var failed: [String: Date] = [:] // a logo that failed is tried again after a while
    private var loading: [String: Task<Data?, Never>] = [:] // the shrunk logo, as PNG
    private let dir: URL = {
        let d = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("logos")
        try? FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        return d
    }()

    private static let px: CGFloat = 120 // drawn at 44 pt, at up to 3×
    private static let maxAge: TimeInterval = 7 * 86_400

    init() { memory.countLimit = 600 }

    func image(_ link: String) async -> UIImage? {
        if let img = memory.object(forKey: link as NSString) { return img }
        if let at = failed[link], Date().timeIntervalSince(at) < 600 { return nil }
        let task: Task<Data?, Never>
        if let running = loading[link] {
            task = running
        } else {
            let file = dir.appendingPathComponent(Self.name(link))
            task = Task.detached(priority: .utility) { Self.load(link, file) }
            loading[link] = task
        }
        let png = await task.value
        loading[link] = nil
        guard let png, let img = UIImage(data: png) else {
            failed[link] = Date()
            return nil
        }
        memory.setObject(img, forKey: link as NSString)
        return img
    }

    /// The stored copy while it is fresh, else the logo downloaded and shrunk.
    private static func load(_ link: String, _ file: URL) -> Data? {
        if let attrs = try? FileManager.default.attributesOfItem(atPath: file.path),
           let at = attrs[.modificationDate] as? Date, Date().timeIntervalSince(at) < maxAge,
           let png = try? Data(contentsOf: file) {
            return png
        }
        var err: NSError?
        guard let data = MobileLogo(link, &err), err == nil, let img = UIImage(data: data),
              let png = shrink(img)?.pngData() else { return nil }
        try? png.write(to: file, options: .atomic)
        return png
    }

    private static func name(_ link: String) -> String {
        SHA256.hash(data: Data(link.utf8)).prefix(10).map { String(format: "%02x", $0) }.joined() + ".png"
    }

    /// The picture fitted in a px × px square, drawn once at that size.
    private static func shrink(_ img: UIImage) -> UIImage? {
        let w = img.size.width, h = img.size.height
        guard w > 0, h > 0 else { return nil }
        let scale = min(1, px / max(w, h))
        let size = CGSize(width: max(1, w * scale), height: max(1, h * scale))
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        return UIGraphicsImageRenderer(size: size, format: format).image { _ in img.draw(in: CGRect(origin: .zero, size: size)) }
    }
}

/// A channel's logo in a rounded square, or its initial while there is none.
/// A dot at the corner tells its signal when known.
struct LogoView: View {
    let link: String?
    let name: String
    var size: CGFloat = 44
    var live: Live?
    @State private var image: UIImage?

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.22).fill(Color.tile)
            if let image {
                Image(uiImage: image).resizable().scaledToFit().padding(size * 0.1)
            } else {
                Text(initial).font(.outfit(.headline, .semibold)).foregroundStyle(Color.muted)
            }
        }
        .frame(width: size, height: size)
        .overlay(alignment: .bottomTrailing) {
            if let live {
                Circle().fill(live.on ? Color.on : Color.err)
                    .frame(width: size * 0.26, height: size * 0.26)
                    .overlay(Circle().stroke(Color.bg, lineWidth: 2))
                    .offset(x: 3, y: 3)
                    .accessibilityLabel(live.on ? t("live_on", Int64(live.peers)) : t("live_off"))
            }
        }
        .task(id: link) {
            image = nil
            guard let link, !link.isEmpty else { return }
            image = await LogoStore.shared.image(link)
        }
    }

    private var initial: String {
        name.first(where: { $0.isLetter || $0.isNumber }).map { String($0).uppercased() } ?? "·"
    }
}
