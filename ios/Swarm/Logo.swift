import CryptoKit
import ImageIO
import Mobile
import SwiftUI

/// Channel logos: downloaded by the core (MobileLogo: the app's route, http
/// links too, GitHub and Wikimedia links fixed), shrunk once to the size
/// they are drawn at, and kept in memory and in the caches folder, so a list
/// scrolls without downloading its logos again.
actor LogoStore {
    static let shared = LogoStore()

    private static let memory = { // safe from any thread
        let c = NSCache<NSString, UIImage>()
        c.countLimit = 600
        return c
    }()

    /// A logo already in memory, for a row to draw at once.
    nonisolated static func cached(_ link: String?) -> UIImage? { link.flatMap { memory.object(forKey: $0 as NSString) } }

    /// The picture, decoded here and not on the main thread as its row draws.
    private static func ready(_ png: Data) async -> UIImage? {
        guard let img = UIImage(data: png) else { return nil }
        return await img.byPreparingForDisplay() ?? img
    }

    private var failed: [String: Date] = [:] // a logo that failed is tried again after a while
    private var loading: [String: Task<Loaded, Never>] = [:] // the shrunk logo, as PNG
    private let dir: URL = {
        let d = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("logos")
        try? FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        return d
    }()

    private static let px: CGFloat = 120 // drawn at 44 pt, at up to 3×
    private static let maxAge: TimeInterval = 7 * 86_400

    func image(_ link: String) async -> UIImage? {
        if let img = Self.cached(link) { return img }
        let file = dir.appendingPathComponent(Self.name(link))
        // A stored copy shows at once: it never waits behind downloads.
        if let png = await Task.detached(priority: .userInitiated, operation: { Self.stored(file, fresh: true) }).value,
           let img = await Self.ready(png) {
            Self.memory.setObject(img, forKey: link as NSString)
            return img
        }
        if let at = failed[link], Date().timeIntervalSince(at) < 600 { return nil }
        // Counted before the download is queued, so it never finds nobody waiting.
        Self.wanted.enter(link)
        let task: Task<Loaded, Never>
        if let running = loading[link] {
            task = running
        } else {
            task = Task { await Self.offPool { Self.download(link, file) } }
            loading[link] = task
        }
        // A row scrolled away stops waiting: a download nobody waits for
        // any more is skipped when its turn comes.
        let left = Left()
        let got = await withTaskCancellationHandler {
            await task.value
        } onCancel: {
            if left.once() { Self.wanted.leave(link) }
        }
        if left.once() { Self.wanted.leave(link) }
        if loading[link] == task { loading[link] = nil }
        switch got {
        case let .png(png):
            guard let img = await Self.ready(png) else { failed[link] = Date(); return nil }
            Self.memory.setObject(img, forKey: link as NSString)
            return img
        case .failed:
            failed[link] = Date()
            return nil
        case .skipped:
            return nil // asked again when it shows again
        }
    }

    private enum Loaded { case png(Data), failed, skipped }

    /// Leaves the wanted count once, whether the wait ended or was cancelled.
    private final class Left: @unchecked Sendable {
        private let lock = NSLock()
        private var done = false
        func once() -> Bool {
            lock.lock()
            defer { lock.unlock() }
            if done { return false }
            done = true
            return true
        }
    }

    /// How many rows wait for each logo, for the download queue to read.
    private final class Wanted: @unchecked Sendable {
        private let lock = NSLock()
        private var count: [String: Int] = [:]
        func enter(_ link: String) { lock.lock(); count[link, default: 0] += 1; lock.unlock() }
        func leave(_ link: String) {
            lock.lock()
            if let n = count[link] { count[link] = n > 1 ? n - 1 : nil }
            lock.unlock()
        }
        func has(_ link: String) -> Bool { lock.lock(); defer { lock.unlock() }; return count[link] != nil }
    }

    private static let wanted = Wanted()

    /// Downloads wait on the network: they run on threads of their own, a few
    /// at a time, never on the ones Swift shares with the rest of the app.
    private static let downloads: OperationQueue = {
        let q = OperationQueue()
        q.maxConcurrentOperationCount = 6
        q.qualityOfService = .utility
        return q
    }()

    private static func offPool<T>(_ work: @escaping () -> T) async -> T {
        await withCheckedContinuation { done in downloads.addOperation { done.resume(returning: work()) } }
    }

    /// The stored copy: only while fresh, or any age.
    private static func stored(_ file: URL, fresh: Bool) -> Data? {
        guard let png = try? Data(contentsOf: file) else { return nil }
        guard fresh else { return png }
        guard let attrs = try? FileManager.default.attributesOfItem(atPath: file.path),
              let at = attrs[.modificationDate] as? Date, Date().timeIntervalSince(at) < maxAge else { return nil }
        return png
    }

    /// The logo downloaded and shrunk; an old stored copy still serves when
    /// the download fails.
    private static func download(_ link: String, _ file: URL) -> Loaded {
        guard wanted.has(link) else { return .skipped }
        var err: NSError?
        guard let data = MobileLogo(link, &err), err == nil, let img = small(data) ?? UIImage(data: data),
              let png = shrink(img)?.pngData() else {
            return stored(file, fresh: false).map(Loaded.png) ?? .failed
        }
        try? png.write(to: file, options: .atomic)
        return .png(png)
    }

    private static func name(_ link: String) -> String {
        SHA256.hash(data: Data(link.utf8)).prefix(10).map { String(format: "%02x", $0) }.joined() + ".png"
    }

    /// The picture read already small: whole, a big one takes tens of
    /// megabytes, and six download at once. Nil if ImageIO cannot read it.
    private static func small(_ data: Data) -> UIImage? {
        guard let src = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary) else { return nil }
        let options = [kCGImageSourceCreateThumbnailFromImageAlways: true,
                       kCGImageSourceCreateThumbnailWithTransform: true,
                       kCGImageSourceThumbnailMaxPixelSize: px] as CFDictionary
        return CGImageSourceCreateThumbnailAtIndex(src, 0, options).map { UIImage(cgImage: $0) }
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
            if let image = LogoStore.cached(link) ?? image {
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
            image = LogoStore.cached(link)
            guard image == nil, let link, !link.isEmpty else { return }
            image = await LogoStore.shared.image(link)
        }
    }

    private var initial: String {
        name.first(where: { $0.isLetter || $0.isNumber }).map { String($0).uppercased() } ?? "·"
    }
}
