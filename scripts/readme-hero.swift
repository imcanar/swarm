// Composes the README's hero image, docs/screenshots/hero.png: the three iPhone
// screenshots in docs/screenshots on the brand's night background, the middle
// one in front, in a honey glow. Run from the repository root
// on a Mac after replacing a screenshot:
//
//   swift scripts/readme-hero.swift
import AppKit
import Foundation

let night = CGColor(srgbRed: 0x0E / 255, green: 0x0F / 255, blue: 0x13 / 255, alpha: 1)
let line = CGColor(srgbRed: 0x2A / 255, green: 0x2E / 255, blue: 0x37 / 255, alpha: 1)
let honey = { (a: CGFloat) in CGColor(srgbRed: 0xF2 / 255, green: 0xB3 / 255, blue: 0x3D / 255, alpha: a) }

func load(_ path: String) -> CGImage {
    let rep = NSBitmapImageRep(data: try! Data(contentsOf: URL(fileURLWithPath: path)))!
    return rep.cgImage!
}

let (w, h) = (1600, 900)
let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0,
                    space: CGColorSpace(name: CGColorSpace.sRGB)!,
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
let full = CGRect(x: 0, y: 0, width: w, height: h)
ctx.addPath(CGPath(roundedRect: full, cornerWidth: 32, cornerHeight: 32, transform: nil))
ctx.setFillColor(night)
ctx.fillPath()

// A soft honey glow behind the middle phone.
let glow = CGGradient(colorsSpace: CGColorSpace(name: CGColorSpace.sRGB)!,
                      colors: [honey(0.22), honey(0)] as CFArray, locations: [0, 1])!
ctx.drawRadialGradient(glow, startCenter: CGPoint(x: w / 2, y: h / 2), startRadius: 0,
                       endCenter: CGPoint(x: w / 2, y: h / 2), endRadius: 620, options: [])

func phone(_ path: String, centreX: CGFloat, height: CGFloat) {
    let img = load(path)
    let width = height * CGFloat(img.width) / CGFloat(img.height)
    let r = CGRect(x: centreX - width / 2, y: (CGFloat(h) - height) / 2, width: width, height: height)
    let radius = width * 0.13
    ctx.saveGState()
    ctx.setShadow(offset: CGSize(width: 0, height: -18), blur: 60, color: CGColor(gray: 0, alpha: 0.7))
    ctx.addPath(CGPath(roundedRect: r.insetBy(dx: -7, dy: -7), cornerWidth: radius + 7, cornerHeight: radius + 7, transform: nil))
    ctx.setFillColor(line)
    ctx.fillPath()
    ctx.restoreGState()
    ctx.saveGState()
    ctx.addPath(CGPath(roundedRect: r, cornerWidth: radius, cornerHeight: radius, transform: nil))
    ctx.clip()
    ctx.draw(img, in: r)
    // The Dynamic Island, which simctl's screenshots leave out.
    let island = CGRect(x: r.minX + width * 0.345, y: r.maxY - height * 0.058, width: width * 0.312, height: height * 0.042)
    ctx.addPath(CGPath(roundedRect: island, cornerWidth: island.height / 2, cornerHeight: island.height / 2, transform: nil))
    ctx.setFillColor(CGColor(gray: 0, alpha: 1))
    ctx.fillPath()
    ctx.restoreGState()
}

phone("docs/screenshots/iphone-channels.png", centreX: CGFloat(w) / 2 - 400, height: 700)
phone("docs/screenshots/iphone-settings.png", centreX: CGFloat(w) / 2 + 400, height: 700)
phone("docs/screenshots/iphone-watch.png", centreX: CGFloat(w) / 2, height: 800)

let out = "docs/screenshots/hero.png"
try NSBitmapImageRep(cgImage: ctx.makeImage()!).representation(using: .png, properties: [:])!
    .write(to: URL(fileURLWithPath: out))
print("wrote \(out) \(w)x\(h)")
