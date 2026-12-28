import AVFoundation
import CoreMedia
import UIKit

/// VLC's pictures, drawn by an AVSampleBufferDisplayLayer: the kind of layer
/// iOS's Picture in Picture can take out of the app. VLCKit 3 has no PiP of its
/// own, so libvlc hands every decoded picture here (its "vmem" output) instead
/// of drawing into a view. VLC keeps the timing and the sound in step: each
/// picture arrives when it is due and is shown at once.
final class FrameSink {
    let layer = AVSampleBufferDisplayLayer()
    /// The picture's sample aspect ratio, asked when VLC sets the picture size:
    /// broadcast HD is often 1440x1080 shown at 16:9.
    var aspect: () -> (Int, Int)? = { nil }

    private let lock = NSLock()
    private var pool: CVPixelBufferPool?
    private var width = 0, height = 0
    private var pixelAspect: (Int, Int) = (1, 1)
    private var format: CMVideoFormatDescription?
    // Where VLC writes if no buffer could be had: it must always get one.
    private var scratch: UnsafeMutableRawPointer?
    private var scratchPitch = 0
    // The pictures VLC holds, by the id it gets back. VLC unlocks a picture
    // before or after showing it, and drops some without showing them: each
    // stays here until it is both unlocked and shown, or past.
    private var frames: [Int: Frame] = [:]
    private var nextID = 1
    private var tv: AVSampleBufferDisplayLayer?
    private var held = false // between channels: the old one's last pictures are not shown
    /// Orders showing a picture against hold's flush: a picture VLC was
    /// handing over as the channel changed never lands after the flush.
    private let showing = NSLock()

    /// A second layer every picture also goes to: the TV's (TVScreen), while
    /// the channel plays there.
    var external: AVSampleBufferDisplayLayer? {
        get { lock.lock(); defer { lock.unlock() }; return tv }
        set { lock.lock(); tv = newValue; lock.unlock() }
    }

    init() {
        layer.videoGravity = .resizeAspect
        layer.backgroundColor = UIColor.black.cgColor
    }

    /// Routes the player's pictures here. The player owns no reference to the
    /// sink, and VLC may still call it after the player is gone, so the sink
    /// keeps itself alive: one small object per player screen.
    func attach(_ player: OpaquePointer) {
        let me = Unmanaged.passRetained(self).toOpaque()
        libvlc_video_set_callbacks(player, { opaque, planes in
            Unmanaged<FrameSink>.fromOpaque(opaque!).takeUnretainedValue().lock(planes!)
        }, { opaque, picture, _ in
            Unmanaged<FrameSink>.fromOpaque(opaque!).takeUnretainedValue().unlock(picture)
        }, { opaque, picture in
            Unmanaged<FrameSink>.fromOpaque(opaque!).takeUnretainedValue().display(picture)
        }, me)
        libvlc_video_set_format_callbacks(player, { opaque, chroma, width, height, pitches, lines in
            Unmanaged<FrameSink>.fromOpaque(opaque!.pointee!).takeUnretainedValue()
                .setup(chroma!, width!, height!, pitches!, lines!)
        }, { opaque in
            Unmanaged<FrameSink>.fromOpaque(opaque!).takeUnretainedValue().cleanup()
        })
    }

    /// Shows nothing until release: VLC stops a channel on a queue of its own
    /// and may still hand over a picture or two of it after the stop.
    func hold() {
        showing.lock()
        defer { showing.unlock() }
        lock.lock()
        held = true
        lock.unlock()
        clear()
    }

    /// Shows the pictures again: the new channel's are the ones arriving.
    func release() {
        lock.lock()
        held = false
        lock.unlock()
    }

    /// Takes the last picture off the screen, and off the TV: a new channel starts on black.
    func clear() {
        for l in [layer, external].compactMap({ $0 }) {
            if #available(iOS 17, *) {
                l.sampleBufferRenderer.flush(removingDisplayedImage: true, completionHandler: nil)
            } else {
                l.flushAndRemoveImage()
            }
        }
    }

    // MARK: libvlc's callbacks, on its video threads

    /// VLC says the picture's size and we answer with the layout of our
    /// buffers: NV12, the format the iPhone's decoder and the layer both use.
    private func setup(_ chroma: UnsafeMutablePointer<CChar>, _ w: UnsafeMutablePointer<UInt32>,
                       _ h: UnsafeMutablePointer<UInt32>, _ pitches: UnsafeMutablePointer<UInt32>,
                       _ lines: UnsafeMutablePointer<UInt32>) -> UInt32 {
        let width = Int(w.pointee + 1) & ~1, height = Int(h.pointee + 1) & ~1 // NV12 needs even sizes
        guard width > 0, height > 0 else { return 0 }
        "NV12".utf8CString.withUnsafeBufferPointer { chroma.update(from: $0.baseAddress!, count: 4) }
        w.pointee = UInt32(width)
        h.pointee = UInt32(height)
        let attrs: [CFString: Any] = [
            kCVPixelBufferPixelFormatTypeKey: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange,
            kCVPixelBufferWidthKey: width,
            kCVPixelBufferHeightKey: height,
            kCVPixelBufferIOSurfacePropertiesKey: [CFString: Any](),
        ]
        var pool: CVPixelBufferPool?
        CVPixelBufferPoolCreate(nil, nil, attrs as CFDictionary, &pool)
        var probe: CVPixelBuffer?
        if let pool { CVPixelBufferPoolCreatePixelBuffer(nil, pool, &probe) }
        guard let probe else { return 0 }
        pitches[0] = UInt32(CVPixelBufferGetBytesPerRowOfPlane(probe, 0))
        pitches[1] = UInt32(CVPixelBufferGetBytesPerRowOfPlane(probe, 1))
        lines[0] = UInt32(height)
        lines[1] = UInt32(height / 2)
        let sar = aspect().flatMap { $0.0 > 0 && $0.1 > 0 ? $0 : nil } ?? (1, 1)
        lock.lock()
        self.pool = pool
        self.width = width
        self.height = height
        pixelAspect = sar
        format = nil
        scratch?.deallocate()
        scratchPitch = max(Int(pitches[0]), Int(pitches[1]))
        scratch = .allocate(byteCount: scratchPitch * height * 3 / 2, alignment: 64)
        lock.unlock()
        return 3
    }

    private func cleanup() {
        lock.lock()
        frames.values.forEach { $0.unlock() }
        frames = [:]
        pool = nil
        format = nil
        scratch?.deallocate()
        scratch = nil
        lock.unlock()
    }

    /// A buffer for VLC to fill. It stays locked for writing until VLC shows
    /// it or drops it.
    private func lock(_ planes: UnsafeMutablePointer<UnsafeMutableRawPointer?>) -> UnsafeMutableRawPointer? {
        lock.lock()
        let pool = pool, scratch = scratch, lumaBytes = scratchPitch * height
        lock.unlock()
        var pb: CVPixelBuffer?
        if let pool { CVPixelBufferPoolCreatePixelBuffer(nil, pool, &pb) }
        guard let pb, CVPixelBufferLockBaseAddress(pb, []) == kCVReturnSuccess else {
            planes[0] = scratch
            planes[1] = scratch.map { $0 + lumaBytes }
            return nil
        }
        planes[0] = CVPixelBufferGetBaseAddressOfPlane(pb, 0)
        planes[1] = CVPixelBufferGetBaseAddressOfPlane(pb, 1)
        lock.lock()
        let id = nextID
        nextID += 1
        frames[id] = Frame(pb)
        // Dropped ones go: each is megabytes of memory. VLC shows a picture before
        // it asks for the next, so the last few keep any that is still due.
        frames = frames.filter { $0.key > id - 4 || !$0.value.unlocked }
        lock.unlock()
        return UnsafeMutableRawPointer(bitPattern: id)
    }

    /// VLC is done writing the picture.
    private func unlock(_ picture: UnsafeMutableRawPointer?) {
        let id = Int(bitPattern: picture)
        lock.lock()
        defer { lock.unlock() }
        guard let frame = frames[id] else { return }
        frame.unlock()
        if frame.shown { frames[id] = nil }
    }

    /// The picture is due: on screen now.
    private func display(_ picture: UnsafeMutableRawPointer?) {
        let id = Int(bitPattern: picture)
        lock.lock()
        guard let frame = frames[id] else { return lock.unlock() }
        frame.unlock() // the layer must not get a buffer still open for writing
        frame.shown = true
        if frame.unlocked { frames[id] = nil }
        let pb = frame.buffer
        let (num, den) = pixelAspect
        let hd = height > 576
        var format = format
        let tv = tv
        lock.unlock()
        CVBufferSetAttachment(pb, kCVImageBufferYCbCrMatrixKey,
                              hd ? kCVImageBufferYCbCrMatrix_ITU_R_709_2 : kCVImageBufferYCbCrMatrix_ITU_R_601_4, .shouldPropagate)
        CVBufferSetAttachment(pb, kCVImageBufferColorPrimariesKey,
                              hd ? kCVImageBufferColorPrimaries_ITU_R_709_2 : kCVImageBufferColorPrimaries_SMPTE_C, .shouldPropagate)
        CVBufferSetAttachment(pb, kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_ITU_R_709_2, .shouldPropagate)
        if num != den {
            CVBufferSetAttachment(pb, kCVImageBufferPixelAspectRatioKey, [
                kCVImageBufferPixelAspectRatioHorizontalSpacingKey: num,
                kCVImageBufferPixelAspectRatioVerticalSpacingKey: den,
            ] as CFDictionary, .shouldPropagate)
        }
        if format == nil || !CMVideoFormatDescriptionMatchesImageBuffer(format!, imageBuffer: pb) {
            format = nil
            CMVideoFormatDescriptionCreateForImageBuffer(allocator: nil, imageBuffer: pb, formatDescriptionOut: &format)
            lock.lock()
            self.format = format
            lock.unlock()
        }
        guard let format else { return }
        showing.lock()
        defer { showing.unlock() }
        lock.lock()
        let held = held
        lock.unlock()
        if held { return }
        enqueue(pb, format, into: layer)
        if let tv { enqueue(pb, format, into: tv) }
    }

    /// Shows the picture on one layer now. Each layer gets its own sample
    /// around the same pixels.
    private func enqueue(_ pb: CVPixelBuffer, _ format: CMVideoFormatDescription, into layer: AVSampleBufferDisplayLayer) {
        var timing = CMSampleTimingInfo(duration: .invalid, presentationTimeStamp: CMClockGetTime(CMClockGetHostTimeClock()),
                                        decodeTimeStamp: .invalid)
        var sample: CMSampleBuffer?
        CMSampleBufferCreateReadyWithImageBuffer(allocator: nil, imageBuffer: pb, formatDescription: format,
                                                 sampleTiming: &timing, sampleBufferOut: &sample)
        guard let sample else { return }
        if let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true) as? [NSMutableDictionary] {
            attachments.first?[kCMSampleAttachmentKey_DisplayImmediately] = true
        }
        if #available(iOS 17, *) {
            let r = layer.sampleBufferRenderer
            if r.status == .failed { r.flush() }
            r.enqueue(sample)
        } else {
            if layer.status == .failed { layer.flush() }
            layer.enqueue(sample)
        }
    }
}

/// One picture VLC is writing or showing.
private final class Frame {
    let buffer: CVPixelBuffer
    private(set) var unlocked = false // VLC is done writing (or the layer needed it first)
    var shown = false

    init(_ buffer: CVPixelBuffer) { self.buffer = buffer }

    func unlock() {
        guard !unlocked else { return }
        unlocked = true
        CVPixelBufferUnlockBaseAddress(buffer, [])
    }
}

/// How the picture fills the screen: whole with bars, cropped, or deformed. In the button's order.
enum Picture: String, CaseIterable {
    case fit, fill, stretch

    var next: Picture { Self.allCases[(Self.allCases.firstIndex(of: self)! + 1) % Self.allCases.count] }

    fileprivate var gravity: AVLayerVideoGravity {
        switch self {
        case .fit: .resizeAspect
        case .fill: .resizeAspectFill
        case .stretch: .resize
        }
    }
}

/// Hosts the sink's layer, sized to the view.
final class SampleView: UIView {
    private let video: AVSampleBufferDisplayLayer
    /// Only sideways: a phone held upright shows the picture whole, as filling
    /// would leave a strip of its centre.
    var picture = Picture.fit {
        didSet { if picture != oldValue { setNeedsLayout() } }
    }

    init(_ video: AVSampleBufferDisplayLayer) {
        self.video = video
        super.init(frame: .zero)
        backgroundColor = .black
        clipsToBounds = true
        isUserInteractionEnabled = false
        layer.addSublayer(video)
    }

    required init?(coder: NSCoder) { fatalError("not from a storyboard") }

    override func layoutSubviews() {
        super.layoutSubviews()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        video.frame = bounds
        video.videoGravity = (bounds.width > bounds.height ? picture : .fit).gravity
        CATransaction.commit()
    }
}
