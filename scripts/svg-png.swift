// Renders an SVG as a PNG of exactly width x height pixels, with the system's
// own SVG reader: package-desktop.sh uses it on a Mac without rsvg-convert.
//   swift svg-png.swift <width> <height> <in.svg> <out.png>
import AppKit

func fail(_ why: String) -> Never {
    FileHandle.standardError.write(Data("svg-png: \(why)\n".utf8))
    exit(1)
}

let args = CommandLine.arguments
guard args.count == 5, let w = Int(args[1]), let h = Int(args[2]), w > 0, h > 0 else { fail("<width> <height> <in.svg> <out.png>") }
// macOS ignores fill-opacity on a shape whose fill is its group's (the mark's
// fading dots came out solid); opacity is the same on shapes without a stroke.
guard let text = try? String(contentsOfFile: args[3], encoding: .utf8),
      let svg = NSImage(data: Data(text.replacingOccurrences(of: "fill-opacity", with: "opacity").utf8)),
      svg.isValid else { fail("cannot read \(args[3])") }
// Pixels of its own: drawing into an NSImage would follow the screen's scale.
guard let space = CGColorSpace(name: CGColorSpace.sRGB),
      let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: space,
                          bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { fail("no bitmap") }
NSGraphicsContext.current = NSGraphicsContext(cgContext: ctx, flipped: false)
svg.draw(in: NSRect(x: 0, y: 0, width: w, height: h))
guard let image = ctx.makeImage(),
      let png = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { fail("no PNG") }
do { try png.write(to: URL(fileURLWithPath: args[4])) } catch { fail("cannot write \(args[4])") }
