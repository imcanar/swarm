// Renders the PNG brand assets that scripts/brand-assets.py describes in a
// JSON file: the Swarm mark (dots on a spiral around a disk with a play
// button cut out), on an optional rounded background, with optional text.
import AppKit
import CoreText
import Foundation

struct Spec: Decodable {
    let honey: String
    let jobs: [Job]
}

struct Job: Decodable {
    let out: String
    let w, h: Int
    let bg: String?
    let radius: Double
    let mark: Mark
    let box: [Double] // x, y (from the top) and size of the 200 x 200 mark
    let text: Label?
    let texts: [Label]? // more lines, for the README and social images
    let ghost: [Double]? // x, y, size of a faint, larger copy of the mark behind
}

struct Mark: Decodable {
    let dots: [[Double]] // x, y, r, alpha
    let centre: Centre

    struct Centre: Decodable {
        let r: Double
        let tri: [[Double]]
        init(from d: Decoder) throws {
            var c = try d.unkeyedContainer()
            r = try c.decode(Double.self)
            tri = try c.decode([[Double]].self)
        }
    }
}

struct Label: Decodable {
    let s: String
    let x, baseline, size: Double
    let font, color: String
}

func color(_ hex: String, _ alpha: Double = 1) -> CGColor {
    let v = UInt32(hex.dropFirst(), radix: 16)!
    return CGColor(srgbRed: CGFloat(v >> 16 & 0xff) / 255, green: CGFloat(v >> 8 & 0xff) / 255,
                   blue: CGFloat(v & 0xff) / 255, alpha: alpha)
}

let spec = try JSONDecoder().decode(Spec.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))

for job in spec.jobs {
    let cs = CGColorSpace(name: CGColorSpace.sRGB)!
    let opaque = job.bg != nil && job.radius == 0
    let ctx = CGContext(data: nil, width: job.w, height: job.h, bitsPerComponent: 8, bytesPerRow: 0, space: cs,
                        bitmapInfo: (opaque ? CGImageAlphaInfo.noneSkipLast : CGImageAlphaInfo.premultipliedLast).rawValue)!
    // Top-left origin, like the SVG the geometry comes from.
    ctx.translateBy(x: 0, y: CGFloat(job.h))
    ctx.scaleBy(x: 1, y: -1)
    let full = CGRect(x: 0, y: 0, width: job.w, height: job.h)
    if let bg = job.bg {
        ctx.addPath(CGPath(roundedRect: full, cornerWidth: job.radius, cornerHeight: job.radius, transform: nil))
        ctx.setFillColor(color(bg))
        ctx.fillPath()
    }

    if let g = job.ghost {
        drawMark(ctx, job.mark, g, alpha: 0.07)
    }
    drawMark(ctx, job.mark, job.box, alpha: 1)

    for t in (job.text.map { [$0] } ?? []) + (job.texts ?? []) {
        draw(ctx, t)
    }

    let rep = NSBitmapImageRep(cgImage: ctx.makeImage()!)
    try rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: job.out))
    print("wrote \(job.out.split(separator: "/").suffix(3).joined(separator: "/")) \(job.w)x\(job.h)")
}

func drawMark(_ ctx: CGContext, _ mark: Mark, _ box: [Double], alpha: Double) {
    ctx.saveGState()
    ctx.translateBy(x: box[0], y: box[1])
    ctx.scaleBy(x: box[2] / 200, y: box[2] / 200)
    for d in mark.dots {
        ctx.setFillColor(color(spec.honey, d[3] * alpha))
        ctx.fillEllipse(in: CGRect(x: d[0] - d[2], y: d[1] - d[2], width: 2 * d[2], height: 2 * d[2]))
    }
    let c = mark.centre
    let disk = CGMutablePath()
    disk.addEllipse(in: CGRect(x: 100 - c.r, y: 100 - c.r, width: 2 * c.r, height: 2 * c.r))
    disk.addLines(between: c.tri.map { CGPoint(x: $0[0], y: $0[1]) })
    disk.closeSubpath()
    ctx.addPath(disk)
    ctx.setFillColor(color(spec.honey, alpha))
    ctx.fillPath(using: .evenOdd)
    ctx.restoreGState()
}

func draw(_ ctx: CGContext, _ t: Label) {
    do {
        let descs = CTFontManagerCreateFontDescriptorsFromURL(URL(fileURLWithPath: t.font) as CFURL) as! [CTFontDescriptor]
        let font = CTFontCreateWithFontDescriptor(descs[0], t.size, nil)
        let str = NSAttributedString(string: t.s, attributes: [
            NSAttributedString.Key(kCTFontAttributeName as String): font,
            NSAttributedString.Key(kCTForegroundColorAttributeName as String): color(t.color),
            NSAttributedString.Key(kCTKernAttributeName as String): -t.size * 0.02,
        ])
        ctx.saveGState()
        ctx.translateBy(x: t.x, y: t.baseline)
        ctx.scaleBy(x: 1, y: -1) // text draws upright in a bottom-left space
        ctx.textPosition = .zero
        CTLineDraw(CTLineCreateWithAttributedString(str), ctx)
        ctx.restoreGState()
    }
}
